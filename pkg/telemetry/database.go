package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"gorm.io/gorm"
)

// These constants are stable operation label values used with ObserveDB.
const (
	ReportPingWrite string = "report_ping_write"
	ReportMarkWrite string = "report_mark_write"
	ReportCacheRead string = "report_cache_read"
	OutageRead      string = "outage_read"
	HistoryRead     string = "history_read"
	SLORead         string = "slo_read"
)

const (
	databaseMetricsNamespace string = "ship_status_dashboard"

	outcomeSuccess  string = "success"
	outcomeNotFound string = "not_found"
	outcomeError    string = "error"
)

type databaseMetricsKey struct{}

// WithDatabaseMetrics registers repository operation metrics and returns a DB handle carrying the observer.
func WithDatabaseMetrics(db *gorm.DB, registry *prometheus.Registry) *gorm.DB {
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: databaseMetricsNamespace, Subsystem: "db", Name: "operation_duration_seconds", Help: "Repository operation duration including connection acquisition and preloads.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}, []string{"operation", "outcome"})
	registry.MustRegister(duration)
	return db.WithContext(context.WithValue(db.Statement.Context, databaseMetricsKey{}, duration))
}

// ObserveDB starts timing an operation and returns a function to defer to record its duration and final error outcome.
// It is a no-op if result is nil.
func ObserveDB(ctx context.Context, operation string, result *error) func() {
	duration, ok := ctx.Value(databaseMetricsKey{}).(*prometheus.HistogramVec)
	if !ok || result == nil {
		return func() {}
	}
	start := time.Now()
	return func() {
		outcome := outcomeSuccess
		if errors.Is(*result, gorm.ErrRecordNotFound) {
			outcome = outcomeNotFound
		} else if *result != nil {
			outcome = outcomeError
		}
		duration.WithLabelValues(operation, outcome).Observe(time.Since(start).Seconds())
	}
}

// RegisterPool registers a collector that reads the current SQL connection pool statistics on each scrape.
func RegisterPool(registry *prometheus.Registry, db *sql.DB) {
	stats := []struct {
		name, help string
		valueType  prometheus.ValueType
		value      func(sql.DBStats) float64
	}{
		{"open_connections", "Number of established connections.", prometheus.GaugeValue, func(stats sql.DBStats) float64 { return float64(stats.OpenConnections) }},
		{"in_use_connections", "Number of connections in use.", prometheus.GaugeValue, func(stats sql.DBStats) float64 { return float64(stats.InUse) }},
		{"idle_connections", "Number of idle connections.", prometheus.GaugeValue, func(stats sql.DBStats) float64 { return float64(stats.Idle) }},
		{"max_open_connections", "Maximum open connections, or zero when unlimited.", prometheus.GaugeValue, func(stats sql.DBStats) float64 { return float64(stats.MaxOpenConnections) }},
		{"wait_total", "Number of waits for a connection.", prometheus.CounterValue, func(stats sql.DBStats) float64 { return float64(stats.WaitCount) }},
		{"wait_seconds_total", "Cumulative seconds spent waiting for connections.", prometheus.CounterValue, func(stats sql.DBStats) float64 { return stats.WaitDuration.Seconds() }},
	}
	registry.MustRegister(prometheus.CollectorFunc(func(ch chan<- prometheus.Metric) {
		snapshot := db.Stats()
		for _, stat := range stats {
			desc := prometheus.NewDesc(prometheus.BuildFQName(databaseMetricsNamespace, "db_pool", stat.name), stat.help, nil, nil)
			ch <- prometheus.MustNewConstMetric(desc, stat.valueType, stat.value(snapshot))
		}
	}))
}
