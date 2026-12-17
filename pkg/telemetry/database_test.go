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

func TestPoolMetricsWithConstrainedPool(t *testing.T) {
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
	require.Equal(t, 1.0, values["ship_dashboard_db_pool_wait_total"])
	require.Positive(t, values["ship_dashboard_db_pool_wait_seconds_total"])
	require.Equal(t, 1.0, values["ship_dashboard_db_pool_open_connections"])
	require.Equal(t, 1.0, values["ship_dashboard_db_pool_in_use_connections"])
	require.Equal(t, 1.0, values["ship_dashboard_db_pool_max_open_connections"])
	require.Contains(t, values, "ship_dashboard_db_pool_idle_connections")
}

func TestDatabaseOperationOutcomes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	registry := prometheus.NewRegistry()
	db = WithDatabaseMetrics(db, registry)
	for _, result := range []error{nil, gorm.ErrRecordNotFound, errors.New("database error not a metric label")} {
		err := result
		ObserveDB(db.Statement.Context, OutageRead, &err)()
	}
	families, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	counts := map[string]uint64{}
	for _, metric := range families[0].GetMetric() {
		for _, label := range metric.GetLabel() {
			if label.GetName() == "outcome" {
				counts[label.GetValue()] = metric.GetHistogram().GetSampleCount()
			}
		}
	}
	require.Equal(t, map[string]uint64{"success": 1, "not_found": 1, "error": 1}, counts)
}
