package telemetry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRegisterPoolWithConstrainedPool(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(1)
	held, err := pool.Conn(context.Background())
	require.NoError(t, err)
	defer func() { require.NoError(t, held.Close()) }()
	registry := prometheus.NewPedanticRegistry()
	RegisterPool(registry, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	_, err = pool.Conn(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	families, err := registry.Gather()
	require.NoError(t, err)
	values := map[string]float64{}
	for _, family := range families {
		metric := family.GetMetric()[0]
		values[family.GetName()] = metric.GetGauge().GetValue() + metric.GetCounter().GetValue()
	}
	require.Equal(t, 1.0, values["ship_status_dashboard_db_pool_wait_total"])
	require.Positive(t, values["ship_status_dashboard_db_pool_wait_seconds_total"])
	require.Equal(t, 1.0, values["ship_status_dashboard_db_pool_open_connections"])
	require.Equal(t, 1.0, values["ship_status_dashboard_db_pool_in_use_connections"])
	require.Equal(t, 1.0, values["ship_status_dashboard_db_pool_max_open_connections"])
	require.Contains(t, values, "ship_status_dashboard_db_pool_idle_connections")
	require.Zero(t, values["ship_status_dashboard_db_pool_idle_connections"])
}

func TestObserveDBOperationOutcomes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	t.Run("nil result does not record metrics", func(t *testing.T) {
		registry := prometheus.NewRegistry()
		instrumented := WithDatabaseMetrics(db, registry)
		ObserveDB(instrumented.Statement.Context, OutageRead, nil)()
		families, err := registry.Gather()
		require.NoError(t, err)
		require.Empty(t, families)
	})
	for _, tc := range []struct {
		outcome string
		err     error
	}{
		{outcome: "success"},
		{outcome: "not_found", err: gorm.ErrRecordNotFound},
		{outcome: "error", err: errors.New("database error not a metric label")},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			registry := prometheus.NewRegistry()
			instrumented := WithDatabaseMetrics(db, registry)
			var result error
			observe := ObserveDB(instrumented.Statement.Context, OutageRead, &result)
			result = tc.err
			observe()
			families, err := registry.Gather()
			require.NoError(t, err)
			require.Len(t, families, 1)
			require.Equal(t, "ship_status_dashboard_db_operation_duration_seconds", families[0].GetName())
			require.Len(t, families[0].GetMetric(), 1)
			metric := families[0].GetMetric()[0]
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			require.Equal(t, map[string]string{"operation": "outage_read", "outcome": tc.outcome}, labels)
			require.EqualValues(t, 1, metric.GetHistogram().GetSampleCount())
		})
	}
}
