package main

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	monitorMetricsNamespace string = "ship_status_component_monitor"

	outcomeHealthy        string = "healthy"
	outcomeUnhealthy      string = "unhealthy"
	outcomeExecutionError string = "execution_error"
	outcomeTransportError string = "transport_error"
	outcomeHTTPRejected   string = "http_rejected"
	outcomeTimeout        string = "timeout"
	outcomeCanceled       string = "canceled"
	probeTypeUnknown      string = "unknown"

	cycleNoDueProbes    string = "no_due_probes"
	cycleCanceled       string = "canceled"
	cycleSuppressed     string = "suppressed"
	cycleNoStatuses     string = "no_statuses"
	cycleDeliveryFailed string = "delivery_failed"
	cycleDelivered      string = "delivered"

	postTransportError string = "transport_error"
	postHTTPRejected   string = "http_rejected"
	postAccepted       string = "accepted"
)

var monitorDurationBuckets = []float64{0.01, 0.1, 0.5, 1, 5, 10, 30, 60, 120, 300, 600}

type monitorMetrics struct {
	cycles             *prometheus.CounterVec
	cycleDuration      *prometheus.HistogramVec
	lastCompletion     prometheus.Gauge
	cycleCadence       prometheus.Gauge
	collectionTimeouts prometheus.Counter
	probes             *prometheus.CounterVec
	probeDuration      *prometheus.HistogramVec
	posts              *prometheus.CounterVec
	postDuration       *prometheus.HistogramVec
}

func newMonitorMetrics(registry *prometheus.Registry) *monitorMetrics {
	metrics := &monitorMetrics{
		cycles: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: monitorMetricsNamespace, Name: "cycles_total", Help: "Completed orchestrator cycles by outcome."}, []string{"outcome"}),
		cycleDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: monitorMetricsNamespace, Name: "cycle_duration_seconds", Help: "Orchestration and delivery time per cycle.",
			Buckets: monitorDurationBuckets}, []string{"outcome"}),
		lastCompletion:     prometheus.NewGauge(prometheus.GaugeOpts{Namespace: monitorMetricsNamespace, Name: "last_cycle_completed_timestamp_seconds", Help: "Unix timestamp of the last completed cycle, or zero before the first cycle."}),
		cycleCadence:       prometheus.NewGauge(prometheus.GaugeOpts{Namespace: monitorMetricsNamespace, Name: "cycle_interval_seconds", Help: "Configured interval in seconds between orchestrator cycles."}),
		collectionTimeouts: prometheus.NewCounter(prometheus.CounterOpts{Namespace: monitorMetricsNamespace, Name: "collection_timeouts_total", Help: "Cycles whose probe collection deadline expired, independently of delivery."}),
		probes:             prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: monitorMetricsNamespace, Name: "probes_total", Help: "Probe executions by type and observed outcome."}, []string{"probe_type", "outcome"}),
		probeDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: monitorMetricsNamespace, Name: "probe_duration_seconds", Help: "Time until a probe result or collection deadline.",
			Buckets: monitorDurationBuckets}, []string{"probe_type", "outcome"}),
		posts: prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: monitorMetricsNamespace, Name: "report_posts_total", Help: "Report POST attempts by delivery outcome."}, []string{"outcome"}),
		postDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: monitorMetricsNamespace, Name: "report_post_duration_seconds", Help: "Elapsed time for attempted report POSTs.",
			Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30}}, []string{"outcome"}),
	}
	registry.MustRegister(metrics.cycles, metrics.cycleDuration, metrics.lastCompletion, metrics.cycleCadence,
		metrics.collectionTimeouts, metrics.probes, metrics.probeDuration, metrics.posts, metrics.postDuration)
	return metrics
}

func (m *monitorMetrics) observeProbe(probeType, outcome string, elapsed time.Duration) {
	if m == nil {
		return
	}
	switch probeType {
	case ProbeTypeHTTP, ProbeTypePrometheus, ProbeTypeSystemd, ProbeTypeJUnit, ProbeTypeJira:
	default:
		probeType = probeTypeUnknown
	}
	m.probes.WithLabelValues(probeType, outcome).Inc()
	m.probeDuration.WithLabelValues(probeType, outcome).Observe(elapsed.Seconds())
}
