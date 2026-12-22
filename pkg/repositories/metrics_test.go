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
	stamp := time.Now()
	for _, testCase := range []struct {
		operation string
		outcome   string
		seed      func(*testing.T, *gorm.DB)
		run       func(*testing.T, *gorm.DB)
	}{
		{operation: telemetry.ReportPingWrite, outcome: "success", run: func(t *testing.T, db *gorm.DB) {
			require.NoError(t, NewGORMComponentPingRepository(db).UpsertComponentReportPing("component", "sub", stamp))
		}},
		{operation: telemetry.ReportMarkWrite, outcome: "success", seed: func(t *testing.T, db *gorm.DB) {
			require.NoError(t, NewGORMComponentPingRepository(db).UpsertComponentReportPing("component", "sub", stamp))
		}, run: func(t *testing.T, db *gorm.DB) {
			require.NoError(t, NewGORMComponentPingRepository(db).MarkReportPersisted("component", "sub", stamp))
		}},
		{operation: telemetry.ReportMarkWrite, outcome: "error", run: func(t *testing.T, db *gorm.DB) {
			require.EqualError(t, NewGORMComponentPingRepository(db).MarkReportPersisted("missing-component", "missing-sub", stamp),
				`report ping row not found when marking persistence for component "missing-component", sub-component "missing-sub"`)
		}},
		{operation: telemetry.ReportCacheRead, outcome: "success", seed: func(t *testing.T, db *gorm.DB) {
			pings := NewGORMComponentPingRepository(db)
			require.NoError(t, pings.UpsertComponentReportPing("component", "sub", stamp))
			require.NoError(t, pings.MarkReportPersisted("component", "sub", stamp))
		}, run: func(t *testing.T, db *gorm.DB) {
			pings, err := NewGORMComponentPingRepository(db).ListPersistedReportPings(context.Background())
			require.NoError(t, err)
			require.Len(t, pings, 1)
		}},
		{operation: telemetry.OutageRead, outcome: "not_found", run: func(t *testing.T, db *gorm.DB) {
			_, err := NewGORMOutageRepository(db).GetOutageByID("component", "sub", 42)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		}},
		{operation: telemetry.HistoryRead, outcome: "success", run: func(t *testing.T, db *gorm.DB) {
			_, err := NewGORMOutageRepository(db).GetOutagesDuring(stamp.Add(-time.Hour), stamp, []types.SubComponentRef{{ComponentSlug: "component", SubSlug: "sub"}})
			require.NoError(t, err)
		}},
		{operation: telemetry.SLORead, outcome: "success", run: func(t *testing.T, db *gorm.DB) {
			_, err := NewGORMSLOWorkspaceRepository(db).ListByTeam(t.Context(), "team")
			require.NoError(t, err)
		}},
	} {
		t.Run(testCase.operation+"/"+testCase.outcome, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, pool.Close()) })
			require.NoError(t, db.AutoMigrate(&types.ComponentReportPing{}, &types.Outage{}, &types.SLOWorkspaceItem{}))
			if testCase.seed != nil {
				testCase.seed(t, db)
			}
			registry := prometheus.NewRegistry()
			testCase.run(t, telemetry.WithDatabaseMetrics(db, registry))
			requireRepositoryMetric(t, registry, testCase.operation, testCase.outcome)
		})
	}
}

func requireRepositoryMetric(t *testing.T, registry *prometheus.Registry, operation, outcome string) {
	t.Helper()
	families, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	require.Equal(t, "ship_status_dashboard_db_operation_duration_seconds", families[0].GetName())
	metrics := families[0].GetMetric()
	require.Len(t, metrics, 1)
	labels := map[string]string{}
	for _, label := range metrics[0].GetLabel() {
		labels[label.GetName()] = label.GetValue()
	}
	wantLabels := map[string]string{"operation": operation, "outcome": outcome}
	if diff := cmp.Diff(wantLabels, labels); diff != "" {
		t.Fatalf("repository metric labels mismatch (-want +got):\n%s", diff)
	}
	require.EqualValues(t, 1, metrics[0].GetHistogram().GetSampleCount())
}
