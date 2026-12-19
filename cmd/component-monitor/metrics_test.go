package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	promapi "github.com/prometheus/client_golang/api"
	promclientv1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"ship-status-dash/cmd/component-monitor/internal/probehttp"
	"ship-status-dash/cmd/component-monitor/junit"
	"ship-status-dash/pkg/types"
)

type metricsTransport func(*http.Request) (*http.Response, error)

func (f metricsTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type metricsProber func(context.Context, chan<- ProbeResult)

func (f metricsProber) Probe(ctx context.Context, results chan<- ProbeResult) { f(ctx, results) }

func probeWithStatus(status types.Status, err error) metricsProber {
	return func(_ context.Context, results chan<- ProbeResult) {
		results <- ProbeResult{ComponentMonitorReportComponentStatus: types.ComponentMonitorReportComponentStatus{
			ComponentSlug: "component", SubComponentSlug: "sub", Status: status,
		}, Error: err}
	}
}

func TestStartOrchestratorWithConfig_CycleIntervalMetric(t *testing.T) {
	for _, tc := range []struct {
		frequency string
		seconds   float64
	}{
		{frequency: "5s", seconds: 5},
		{frequency: "1250ms", seconds: 1.25},
	} {
		t.Run(tc.frequency, func(t *testing.T) {
			config := &types.ComponentMonitorConfig{
				Frequency: tc.frequency,
				Components: []types.MonitoringComponent{{
					ComponentSlug:    "component",
					SubComponentSlug: "sub",
					HTTPMonitor:      &types.HTTPMonitor{URL: "http://localhost", Code: http.StatusOK, RetryAfter: "100ms"},
				}},
			}
			registry := prometheus.NewRegistry()
			metrics := newMonitorMetrics(registry)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			metrics.cycleCadence.Set(3)
			stopped := false
			stopPrevious := func() {
				sample := &dto.Metric{}
				require.NoError(t, metrics.cycleCadence.Write(sample))
				require.Equal(t, 3.0, sample.GetGauge().GetValue(), "cadence must not change before the old cycle stops")
				stopped = true
			}
			stop, err := startOrchestratorWithConfig(config, "", "http://localhost", "monitor", "", logrus.New(), ctx, metrics, stopPrevious)
			require.NoError(t, err)
			t.Cleanup(stop)
			require.True(t, stopped)

			families, err := registry.Gather()
			require.NoError(t, err)
			index := slices.IndexFunc(families, func(family *dto.MetricFamily) bool {
				return family.GetName() == "ship_status_component_monitor_cycle_interval_seconds"
			})
			require.NotEqual(t, -1, index, "missing cycle interval metric")
			samples := families[index].GetMetric()
			require.Len(t, samples, 1)
			require.Equal(t, tc.seconds, samples[0].GetGauge().GetValue())
		})
	}
}

func TestMonitorCycleMetrics(t *testing.T) {
	healthy := probeWithStatus(types.StatusHealthy, nil)
	unhealthy := probeWithStatus(types.StatusDown, nil)
	failed := probeWithStatus("", errors.New("probe failed"))
	blocked := metricsProber(func(ctx context.Context, _ chan<- ProbeResult) { <-ctx.Done() })
	for _, tc := range []struct {
		name, cycle, delivery string
		probeOutcomes         map[string]float64
		probes                []Prober
		status                int
		transportError        bool
		collectionTimeout     bool
		cancelCycle           bool
	}{
		{name: "no probes due", cycle: cycleNoDueProbes},
		{name: "nothing to report after errors", cycle: cycleNoStatuses, probes: []Prober{failed}, probeOutcomes: map[string]float64{outcomeExecutionError: 1}},
		{name: "mass failure suppressed", cycle: cycleSuppressed, probes: []Prober{unhealthy, unhealthy, unhealthy}, probeOutcomes: map[string]float64{outcomeUnhealthy: 3}},
		{name: "partial delivery after collection timeout", cycle: cycleDelivered, delivery: postAccepted, status: http.StatusOK,
			probes: []Prober{healthy, blocked}, probeOutcomes: map[string]float64{outcomeHealthy: 1, outcomeTimeout: 1}, collectionTimeout: true},
		{name: "canceled cycle does not deliver partial results", cycle: cycleCanceled, cancelCycle: true,
			probes: []Prober{healthy, blocked}, probeOutcomes: map[string]float64{outcomeHealthy: 1, outcomeCanceled: 1}},
		{name: "unhealthy result delivered", cycle: cycleDelivered, delivery: postAccepted, status: http.StatusOK, probes: []Prober{unhealthy}, probeOutcomes: map[string]float64{outcomeUnhealthy: 1}},
		{name: "transport failure", cycle: cycleDeliveryFailed, delivery: postTransportError, transportError: true, probes: []Prober{healthy}, probeOutcomes: map[string]float64{outcomeHealthy: 1}},
		{name: "HTTP rejection", cycle: cycleDeliveryFailed, delivery: postHTTPRejected, status: http.StatusServiceUnavailable, probes: []Prober{healthy}, probeOutcomes: map[string]float64{outcomeHealthy: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metrics := newMonitorMetrics(prometheus.NewRegistry())
			client := NewReportClient("http://dashboard", "monitor", "", metrics)
			posts := 0
			client.httpClient.Transport = metricsTransport(func(req *http.Request) (*http.Response, error) {
				posts++
				require.Equal(t, http.MethodPost, req.Method)
				if tc.transportError {
					return nil, errors.New("connection failed")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			frequency := 100 * time.Millisecond
			schedule := scheduleAtFrequency(tc.probes, frequency)
			for index := range schedule {
				schedule[index].probeType = ProbeTypeHTTP
			}
			orchestrator := NewProbeOrchestrator(schedule, frequency, client, logrus.New(), metrics)
			if tc.cancelCycle {
				synctest.Test(t, func(test *testing.T) {
					ctx, cancel := context.WithCancel(test.Context())
					defer cancel()
					go orchestrator.runOnce(ctx)
					synctest.Wait()
					cancel()
					synctest.Wait()
				})
			} else {
				orchestrator.runOnce(t.Context())
			}
			metric := &dto.Metric{}
			require.NoError(t, metrics.cycles.WithLabelValues(tc.cycle).Write(metric))
			require.Equal(t, 1.0, metric.GetCounter().GetValue())
			requireDurationCount := func(observer prometheus.Observer, want uint64) {
				t.Helper()
				histogram, ok := observer.(prometheus.Histogram)
				require.True(t, ok)
				sample := &dto.Metric{}
				require.NoError(t, histogram.Write(sample))
				require.Equal(t, want, sample.GetHistogram().GetSampleCount())
			}
			requireDurationCount(metrics.cycleDuration.WithLabelValues(tc.cycle), 1)
			require.NoError(t, metrics.lastCompletion.Write(metric))
			require.Positive(t, metric.GetGauge().GetValue())
			require.NoError(t, metrics.collectionTimeouts.Write(metric))
			require.Equal(t, tc.collectionTimeout, metric.GetCounter().GetValue() == 1)
			for outcome, want := range tc.probeOutcomes {
				require.NoError(t, metrics.probes.WithLabelValues(ProbeTypeHTTP, outcome).Write(metric))
				require.Equal(t, want, metric.GetCounter().GetValue())
				requireDurationCount(metrics.probeDuration.WithLabelValues(ProbeTypeHTTP, outcome), uint64(want))
			}
			if tc.delivery == "" {
				require.Zero(t, posts)
				return
			}
			require.Equal(t, 1, posts)
			require.NoError(t, metrics.posts.WithLabelValues(tc.delivery).Write(metric))
			require.Equal(t, 1.0, metric.GetCounter().GetValue())
			requireDurationCount(metrics.postDuration.WithLabelValues(tc.delivery), 1)
		})
	}
}

func TestClassifyProbe(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		status     types.Status
		err        error
	}{
		{name: "healthy", status: types.StatusHealthy, want: outcomeHealthy},
		{name: "unhealthy", status: types.StatusDown, want: outcomeUnhealthy},
		{name: "probe deadline", err: &probehttp.TransportError{Cause: context.DeadlineExceeded}, want: outcomeTimeout},
		{name: "probe canceled", err: &probehttp.TransportError{Cause: context.Canceled}, want: outcomeCanceled},
		{name: "probe execution error", err: errors.New("invalid probe"), want: outcomeExecutionError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := ProbeResult{ComponentMonitorReportComponentStatus: types.ComponentMonitorReportComponentStatus{Status: tc.status}, Error: tc.err}
			require.Equal(t, tc.want, classifyProbe(result))
		})
	}
}

func TestRemoteProbeFailureOutcomes(t *testing.T) {
	for _, failure := range []struct {
		name, want, body string
		code             int
		err              error
	}{
		{name: "network failure", want: outcomeTransportError, err: errors.New("connection failed")},
		{name: "rejected request", want: outcomeHTTPRejected, code: http.StatusBadRequest, body: `{"status":"error","errorType":"bad_data","error":"invalid request"}`},
		{name: "invalid success body", want: outcomeExecutionError, code: http.StatusOK, body: "invalid"},
	} {
		t.Run(failure.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := metricsTransport(func(*http.Request) (*http.Response, error) {
					if failure.err != nil {
						return nil, failure.err
					}
					return &http.Response{StatusCode: failure.code, Body: io.NopCloser(strings.NewReader(failure.body))}, nil
				})
				client := &http.Client{Transport: transport}
				promClient, err := promapi.NewClient(promapi.Config{Address: "http://prometheus.test", RoundTripper: transport})
				require.NoError(t, err)
				promAPI := promclientv1.NewAPI(probePrometheusClient{Client: promClient})
				for _, probe := range []Prober{
					NewJiraProber("component", "sub", "http://jira.test", "project = test", types.SeverityDown, client),
					NewPrometheusProber("component", "sub", promAPI, []types.PrometheusQuery{{Query: "up"}}),
				} {
					results := make(chan ProbeResult, 1)
					probe.Probe(t.Context(), results)
					require.Equal(t, failure.want, classifyProbe(<-results), "prober: %T", probe)
				}
				if failure.code != http.StatusOK {
					probe := junitProber{prober: junit.NewJUnitProber("component", "sub", "", []string{"job"}, time.Hour, types.SeverityDown,
						junit.JUnitProberSettings{ArtifactPath: "artifacts/junit.xml"}, client)}
					results := make(chan ProbeResult, 1)
					probe.Probe(t.Context(), results)
					require.Equal(t, failure.want, classifyProbe(<-results))
				}
			})
		})
	}
}
