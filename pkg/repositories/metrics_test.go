package repositories

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"ship-status-dash/pkg/telemetry"
	"ship-status-dash/pkg/types"
)

func TestRepositoryOperationMetrics(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.AutoMigrate(&types.ComponentReportPing{}, &types.Outage{}, &types.SLOWorkspaceItem{}))
	registry := prometheus.NewRegistry()
	db = telemetry.WithDatabaseMetrics(db, registry)
	pings := NewGORMComponentPingRepository(db)
	stamp := time.Now()
	require.EqualError(t, pings.MarkReportPersisted("missing-component", "missing-sub", stamp),
		`report ping row not found when marking persistence for component "missing-component", sub-component "missing-sub"`)
	require.NoError(t, pings.UpsertComponentReportPing("component", "sub", stamp))
	require.NoError(t, pings.MarkReportPersisted("component", "sub", stamp))
	_, err = pings.ListPersistedReportPings(context.Background())
	require.NoError(t, err)
	outages := NewGORMOutageRepository(db)
	_, err = outages.GetOutageByID("component", "sub", 42)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = outages.GetOutagesDuring(stamp.Add(-time.Hour), stamp, []types.SubComponentRef{{ComponentSlug: "component", SubSlug: "sub"}})
	require.NoError(t, err)
	_, err = NewGORMSLOWorkspaceRepository(db).ListByTeam("team")
	require.NoError(t, err)
	families, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	counts := map[[2]string]uint64{}
	for _, metric := range families[0].GetMetric() {
		var operation, outcome string
		for _, label := range metric.GetLabel() {
			switch label.GetName() {
			case "operation":
				operation = label.GetValue()
			case "outcome":
				outcome = label.GetValue()
			}
		}
		counts[[2]string{operation, outcome}] = metric.GetHistogram().GetSampleCount()
	}
	want := map[[2]string]uint64{
		{telemetry.ReportPingWrite, "success"}: 1, {telemetry.ReportMarkWrite, "success"}: 1, {telemetry.ReportMarkWrite, "error"}: 1,
		{telemetry.ReportCacheRead, "success"}: 1, {telemetry.OutageRead, "not_found"}: 1,
		{telemetry.HistoryRead, "success"}: 1, {telemetry.SLORead, "success"}: 1,
	}
	if diff := cmp.Diff(want, counts); diff != "" {
		t.Errorf("repository metric counts mismatch (-want +got):\n%s", diff)
	}
}
