package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/outage"
	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/types"
)

func TestDashboardAPIMetrics(t *testing.T) {
	t.Setenv("SKIP_AUTH", "")
	cfg := config.CreateTestConfigManager(repositories.TestConfig(true, false))
	newHandler := func(metrics *dashboardMetrics) http.Handler {
		return NewServer(cfg, logrus.New(), "*", nil, nil, &outage.MockOutageManager{}, &repositories.MockComponentPingRepository{}, nil, nil, nil, metrics).setupRoutes()
	}
	metrics := newDashboardMetrics(prometheus.NewRegistry())
	handler := newHandler(metrics)
	for _, tc := range []struct{ method, path, label, statusClass string }{
		{http.MethodGet, "/api/status/private-id?key=not-a-label", "/api/status/{componentName}", "4xx"},
		{http.MethodPost, "/api/component-monitor/report", "/api/component-monitor/report", "4xx"},
		{"UNRECOGNIZED", "/api/private-payload", "unmatched", "4xx"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			method := tc.method
			if method == "UNRECOGNIZED" {
				method = "other"
			}
			metric := &dto.Metric{}
			require.NoError(t, metrics.requests.WithLabelValues(tc.label, method, tc.statusClass).Write(metric))
			require.Equal(t, 1.0, metric.GetCounter().GetValue())
			histogram, ok := metrics.requestTime.WithLabelValues(tc.label, method, tc.statusClass).(prometheus.Histogram)
			require.True(t, ok)
			require.NoError(t, histogram.Write(metric))
			require.EqualValues(t, 1, metric.GetHistogram().GetSampleCount())
		})
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.NotContains(t, recorder.Body.String(), "ship_dashboard_http_requests_total")

	t.Run("non-API requests emit no HTTP metrics", func(t *testing.T) {
		registry := prometheus.NewRegistry()
		handler := newHandler(newDashboardMetrics(registry))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
		require.Equal(t, http.StatusOK, recorder.Code)
		families, err := registry.Gather()
		require.NoError(t, err)
		require.Len(t, families, 1)
		require.Equal(t, "ship_dashboard_report_entries_total", families[0].GetName())
	})
}

func TestReportPersistenceMetrics(t *testing.T) {
	for _, tc := range []struct {
		name, wantedOutcome                        string
		failOutageWrite, failMarker, failPingWrite bool
		wantStatus                                 int
	}{
		{name: "successful entry", wantedOutcome: reportPersisted, wantStatus: http.StatusOK},
		{name: "failed outage write still returns HTTP success", wantedOutcome: reportFailed, failOutageWrite: true, wantStatus: http.StatusOK},
		{name: "failed persistence marker still returns HTTP success", wantedOutcome: reportFailed, failMarker: true, wantStatus: http.StatusOK},
		{name: "failed ping skips remaining entries", wantedOutcome: reportFailed, failPingWrite: true, wantStatus: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metrics := newDashboardMetrics(prometheus.NewRegistry())
			manager := &outage.MockOutageManager{}
			if tc.failOutageWrite {
				manager.CreateOutageFn = func(*types.Outage, []types.Reason, string) error { return errors.New("write failed") }
			}
			marked := 0
			pings := &repositories.MockComponentPingRepository{MarkPersistedFn: func(_, _ string, _ time.Time) error {
				if tc.failMarker {
					return errors.New("marker failed")
				}
				marked++
				return nil
			}}
			cfg := config.CreateTestConfigManager(repositories.TestConfig(true, false))
			handler := NewHandlers(logrus.New(), cfg, manager, pings, nil, nil, nil, nil, metrics)
			report := singleStatusReport(types.StatusDown, types.Reason{Type: types.CheckTypeHTTP, Check: "health"})
			if tc.failPingWrite {
				pings.UpsertError = errors.New("ping failed")
				report.Statuses = append(report.Statuses, report.Statuses[0])
			}
			body, err := json.Marshal(report)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/api/component-monitor/report", bytes.NewReader(body))
			recorder := httptest.NewRecorder()
			handler.PostComponentMonitorReportJSON(recorder, req.WithContext(context.WithValue(req.Context(), userContextKey, "test-sa")))
			require.Equal(t, tc.wantStatus, recorder.Code)
			metric := &dto.Metric{}
			require.NoError(t, metrics.reportEntries.WithLabelValues(tc.wantedOutcome).Write(metric))
			require.Equal(t, 1.0, metric.GetCounter().GetValue())
			require.Equal(t, tc.wantedOutcome == reportPersisted, marked == 1)
			if tc.failPingWrite {
				require.NoError(t, metrics.reportEntries.WithLabelValues(reportSkipped).Write(metric))
				require.Equal(t, 1.0, metric.GetCounter().GetValue())
			}
		})
	}
}

func TestReportFreshnessUsesDurableSnapshots(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/reports.db"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.AutoMigrate(&types.ComponentReportPing{}))
	cfg := repositories.TestConfig(true, false)
	cfg.Components[0].Subcomponents[0].Monitoring.Frequency = "1m30s"
	component, sub := cfg.Components[0].Slug, cfg.Components[0].Subcomponents[0].Slug
	pings := repositories.NewGORMComponentPingRepository(db)
	loads := 0
	var loadErr error
	newCache := func() (*reportFreshness, *prometheus.Registry) {
		freshness := newReportFreshness(func() *types.DashboardConfig { return cfg }, func(ctx context.Context) ([]types.ComponentReportPing, error) {
			loads++
			if loadErr != nil {
				return nil, loadErr
			}
			return pings.ListPersistedReportPings(ctx)
		})
		registry := prometheus.NewRegistry()
		registry.MustRegister(freshness)
		return freshness, registry
	}
	read := func(registry *prometheus.Registry) map[string]float64 {
		before := loads
		families, err := registry.Gather()
		require.NoError(t, err)
		require.Equal(t, before, loads, "scraping must not run SQL")
		values := map[string]float64{}
		for _, family := range families {
			require.Len(t, family.Metric, 1)
			values[family.GetName()] = family.Metric[0].GetGauge().GetValue()
		}
		return values
	}
	const lastMetric = "ship_dashboard_report_last_persisted_timestamp_seconds"
	const availability = "ship_dashboard_report_cache_available"
	const cadence = "ship_dashboard_report_expected_interval_seconds"
	cache, registry := newCache()
	require.NotContains(t, read(registry), lastMetric)
	stamp := time.Now().Truncate(time.Second)
	require.NoError(t, pings.UpsertComponentReportPing(component, sub, stamp))
	require.NoError(t, cache.refresh(context.Background()))
	require.Equal(t, map[string]float64{availability: 1, cadence: 90, lastMetric: 0}, read(registry))
	require.NoError(t, pings.MarkReportPersisted(component, sub, stamp))
	require.NoError(t, pings.MarkReportPersisted(component, sub, stamp.Add(-time.Minute)))
	require.NoError(t, pings.UpsertComponentReportPing(component, sub, stamp.Add(time.Minute)))
	cache, registry = newCache()
	require.NoError(t, cache.refresh(context.Background()))
	require.Equal(t, float64(stamp.Unix()), read(registry)[lastMetric])
	cache.snapshot.Store(&reportSnapshot{loadedAt: time.Now().Add(-2 * reportCacheMaxAge)})
	require.Equal(t, map[string]float64{availability: 0, cadence: 90}, read(registry))
	loadErr = errors.New("database unavailable")
	require.ErrorIs(t, cache.refresh(context.Background()), loadErr)
	require.Equal(t, map[string]float64{availability: 0, cadence: 90}, read(registry))
}
