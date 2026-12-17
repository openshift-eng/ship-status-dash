package telemetry

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"gorm.io/gorm"
)

const (
	ReportPingWrite = "report_ping_write"
	ReportMarkWrite = "report_mark_write"
	ReportCacheRead = "report_cache_read"
	OutageRead      = "outage_read"
	HistoryRead     = "history_read"
	SLORead         = "slo_read"
)

type databaseMetricsKey struct{}

func WithDatabaseMetrics(db *gorm.DB, registry *prometheus.Registry) *gorm.DB {
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "ship_dashboard_db_operation_duration_seconds", Help: "Repository operation duration including connection acquisition and preloads.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
	}, []string{"operation", "outcome"})
	registry.MustRegister(duration)
	return db.WithContext(context.WithValue(db.Statement.Context, databaseMetricsKey{}, duration))
}

func ObserveDB(ctx context.Context, operation string, result *error) func() {
	duration, ok := ctx.Value(databaseMetricsKey{}).(*prometheus.HistogramVec)
	if !ok {
		return func() {}
	}
	start := time.Now()
	return func() {
		outcome := "success"
		if errors.Is(*result, gorm.ErrRecordNotFound) {
			outcome = "not_found"
		} else if *result != nil {
			outcome = "error"
		}
		duration.WithLabelValues(operation, outcome).Observe(time.Since(start).Seconds())
	}
}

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
			desc := prometheus.NewDesc("ship_dashboard_db_pool_"+stat.name, stat.help, nil, nil)
			ch <- prometheus.MustNewConstMetric(desc, stat.valueType, stat.value(snapshot))
		}
	}))
}
