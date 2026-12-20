package slo

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

func payloadWorkspace(streams ...string) *types.SLOWorkspace {
	return payloadWorkspaceMin(1, streams...)
}

func payloadWorkspaceMin(min int, streams ...string) *types.SLOWorkspace {
	settings := payloadv1.Settings{Window: "24h", MinAccepted: min, RecentPayloads: 2}
	for _, name := range streams {
		settings.Streams = append(settings.Streams, payloadv1.Stream{ReleaseController: "amd64", Name: name})
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		panic(err)
	}
	return &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion, Spec: raw}
}

func intPtr(v int) *int { return &v }

func payloadWorkspaceStreams(streams []payloadv1.Stream) *types.SLOWorkspace {
	settings := payloadv1.Settings{Window: "24h", MinAccepted: 1, RecentPayloads: 2, Streams: streams}
	raw, err := json.Marshal(settings)
	if err != nil {
		panic(err)
	}
	return &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion, Spec: raw}
}

func at(t time.Time) *time.Time {
	return &t
}

func payloadResult(t *testing.T, ev Evaluation) payloadv1.Result {
	t.Helper()
	var result payloadv1.Result
	require.NoError(t, json.Unmarshal(ev.Result, &result))
	return result
}

func TestEvaluate(t *testing.T) {
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	oldAccepted := now.Add(-32 * time.Hour)
	newestAccepted := now.Add(-6 * time.Hour)
	inWindow := now.Add(-2 * time.Hour)

	cutoff := now.Add(-24 * time.Hour)
	justBefore := cutoff.Add(-time.Millisecond)

	tests := []struct {
		name              string
		team              *types.TeamSLOConfig
		items             []types.SLOWorkspaceItem
		wantLen           int
		wantMet           bool
		wantAccepted      []int
		wantStreamMet     []bool
		wantLast          []*time.Time
		wantWindow        string
		wantMin           int
		wantStreamWindows []string
		wantStreamTargets []*payloadv1.Target
	}{
		{
			name: "pending does not affect acceptance or a stream that misses the window",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", DisplayName: "1 accepted payload per day", Source: payloadv1.Source,
				Workspace: payloadWorkspace("5.1.0-0.nightly", "5.0.0-0.nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: "Accepted", OccurredAt: newestAccepted},
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: "Rejected", OccurredAt: now.Add(-2 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: payloadv1.OutcomePending, OccurredAt: now},
				{Kind: payloadv1.Kind, GroupKey: "5.0.0-0.nightly", Outcome: "Accepted", OccurredAt: oldAccepted},
				{Kind: payloadv1.Kind, GroupKey: "5.0.0-0.nightly", Outcome: "Rejected", OccurredAt: now.Add(-3 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "5.0.0-0.nightly", Outcome: payloadv1.OutcomePending, OccurredAt: now},
				{Kind: payloadv1.Kind, GroupKey: "4.19-gone", Outcome: "Accepted", OccurredAt: now.Add(-time.Hour)},
			},
			wantLen: 1, wantMet: false, wantWindow: "24h", wantMin: 1, wantAccepted: []int{1, 0}, wantStreamMet: []bool{true, false},
			wantLast: []*time.Time{&newestAccepted, &oldAccepted},
		},
		{
			name: "ignores future payloads",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspace("5.1.0-0.nightly", "5.0.0-0.nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: "Accepted", OccurredAt: now.Add(48 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: "Accepted", OccurredAt: inWindow},
				{Kind: payloadv1.Kind, GroupKey: "5.1.0-0.nightly", Outcome: "Accepted", OccurredAt: now},
				{Kind: payloadv1.Kind, GroupKey: "5.0.0-0.nightly", Outcome: "Accepted", OccurredAt: now.Add(time.Hour)},
			},
			wantLen: 1, wantMet: false, wantAccepted: []int{2, 0}, wantStreamMet: []bool{true, false},
			wantLast: []*time.Time{at(now), nil},
		},
		{
			name: "force-accepted payloads with or without failed jobs meet min_accepted of 2",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceMin(2, "nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{
					Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-3 * time.Hour),
					Details: json.RawMessage(`{"payload_url":"https://example.com/payload","controller_verdict":"Rejected","jobs":[{"name":"failed-job","url":"https://example.com/job","state":"failure"}]}`),
				},
				{
					Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-time.Hour),
					Details: json.RawMessage(`{"payload_url":"https://example.com/payload","controller_verdict":"Rejected","jobs":[]}`),
				},
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-time.Minute)},
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Failed", OccurredAt: now},
			},
			wantLen: 1, wantMet: true, wantWindow: "24h", wantMin: 2, wantAccepted: []int{2}, wantStreamMet: []bool{true},
		},
		{
			name: "misses when accepted count is below min_accepted",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceMin(2, "nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: inWindow},
			},
			wantLen: 1, wantMet: false, wantWindow: "24h", wantMin: 2, wantAccepted: []int{1}, wantStreamMet: []bool{false},
		},
		{
			name: "counts one above min_accepted",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceMin(2, "nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-5 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-4 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-3 * time.Hour)},
			},
			wantLen: 1, wantMet: true, wantMin: 2, wantAccepted: []int{3}, wantStreamMet: []bool{true},
		},
		{
			name: "counts the cutoff and records an older miss as last accepted",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspace("at-cutoff", "before-cutoff"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "at-cutoff", Outcome: "Accepted", OccurredAt: cutoff},
				{Kind: payloadv1.Kind, GroupKey: "before-cutoff", Outcome: "Accepted", OccurredAt: justBefore},
				{Kind: payloadv1.Kind, GroupKey: "at-cutoff", Outcome: "Accepted", OccurredAt: now.Add(time.Hour)},
			},
			wantLen: 1, wantMet: false, wantAccepted: []int{1, 0}, wantStreamMet: []bool{true, false},
			wantLast: []*time.Time{at(cutoff), at(justBefore)},
		},
		{
			name: "counts a payload at now",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspace("nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now},
			},
			wantLen: 1, wantMet: true, wantAccepted: []int{1}, wantStreamMet: []bool{true},
			wantLast: []*time.Time{at(now)},
		},
		{
			name: "ignores a future payload for the count and last accepted time",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspace("nightly"),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(time.Hour)},
			},
			wantLen: 1, wantMet: false, wantAccepted: []int{0}, wantStreamMet: []bool{false},
			wantLast: []*time.Time{nil},
		},
		{
			name: "stream with custom window meets while global misses",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceStreams([]payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
					{ReleaseController: "amd64", Name: "multi-arch", Window: "168h"},
				}),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: inWindow},
				{Kind: payloadv1.Kind, GroupKey: "multi-arch", Outcome: "Accepted", OccurredAt: now.Add(-72 * time.Hour)},
			},
			wantLen: 1, wantMet: true, wantWindow: "24h", wantMin: 1,
			wantAccepted: []int{1, 1}, wantStreamMet: []bool{true, true},
		},
		{
			name: "stream with custom window misses outside its window",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceStreams([]payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
					{ReleaseController: "amd64", Name: "multi-arch", Window: "48h"},
				}),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: inWindow},
				{Kind: payloadv1.Kind, GroupKey: "multi-arch", Outcome: "Accepted", OccurredAt: now.Add(-72 * time.Hour)},
			},
			wantLen: 1, wantMet: false, wantWindow: "24h", wantMin: 1,
			wantAccepted: []int{1, 0}, wantStreamMet: []bool{true, false},
		},
		{
			name: "stream with custom min_accepted",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceStreams([]payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
					{ReleaseController: "amd64", Name: "strict", MinAccepted: intPtr(3)},
				}),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: inWindow},
				{Kind: payloadv1.Kind, GroupKey: "strict", Outcome: "Accepted", OccurredAt: now.Add(-2 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "strict", Outcome: "Accepted", OccurredAt: now.Add(-4 * time.Hour)},
			},
			wantLen: 1, wantMet: false, wantMin: 1,
			wantAccepted: []int{1, 2}, wantStreamMet: []bool{true, false},
		},
		{
			name: "per-stream overrides are reflected in result",
			team: &types.TeamSLOConfig{Team: "TRT", SLOs: []types.NamedSLO{{
				Name: "accepted-payload-per-day", Source: payloadv1.Source,
				Workspace: payloadWorkspaceStreams([]payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
					{ReleaseController: "amd64", Name: "multi-arch", Window: "168h", MinAccepted: intPtr(2)},
				}),
			}}},
			items: []types.SLOWorkspaceItem{
				{Kind: payloadv1.Kind, GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-2 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "multi-arch", Outcome: "Accepted", OccurredAt: now.Add(-72 * time.Hour)},
				{Kind: payloadv1.Kind, GroupKey: "multi-arch", Outcome: "Accepted", OccurredAt: now.Add(-120 * time.Hour)},
			},
			wantLen: 1, wantMet: true, wantWindow: "24h", wantMin: 1,
			wantAccepted: []int{1, 2}, wantStreamMet: []bool{true, true},
			wantStreamWindows: []string{"", "168h"},
			wantStreamTargets: []*payloadv1.Target{nil, {MinAccepted: 2}},
		},
		{
			name:    "ignores unknown source",
			team:    &types.TeamSLOConfig{SLOs: []types.NamedSLO{{Name: "other", Source: "prometheus"}}},
			wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Evaluate(now, tt.team, tt.items)
			require.NoError(t, err)
			require.Len(t, got, tt.wantLen)
			if tt.wantLen == 0 {
				return
			}
			assert.Equal(t, tt.wantMet, got[0].Met)
			result := payloadResult(t, got[0])
			if tt.wantWindow != "" {
				assert.Equal(t, tt.wantWindow, result.Window)
				assert.Equal(t, tt.wantMin, result.Target.MinAccepted)
			}
			require.Len(t, result.Streams, len(tt.wantAccepted))
			require.Len(t, tt.wantStreamMet, len(tt.wantAccepted))
			for i, accepted := range tt.wantAccepted {
				assert.Equal(t, accepted, result.Streams[i].Accepted)
				assert.Equal(t, tt.wantStreamMet[i], result.Streams[i].Met)
			}
			if tt.wantLast != nil {
				require.Len(t, tt.wantLast, len(result.Streams))
				for i, want := range tt.wantLast {
					got := result.Streams[i].LastAcceptedAt
					if want == nil {
						assert.Nil(t, got)
						continue
					}
					require.NotNil(t, got)
					assert.True(t, got.Equal(*want), "stream %d last accepted %s, want %s", i, got, want)
				}
			}
			if tt.wantStreamWindows != nil {
				for i, want := range tt.wantStreamWindows {
					assert.Equal(t, want, result.Streams[i].Window, "stream %d window", i)
				}
			}
			if tt.wantStreamTargets != nil {
				for i, want := range tt.wantStreamTargets {
					assert.Equal(t, want, result.Streams[i].Target, "stream %d target", i)
				}
			}
		})
	}
}

func TestPrunePerStreamWindow(t *testing.T) {
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name           string
		items          []types.SLOWorkspaceItem
		settings       payloadv1.Settings
		wantNotDropped []uint
		wantDropped    []uint
	}{
		{
			name: "respects per-stream 168h window",
			items: []types.SLOWorkspaceItem{
				{Model: gorm.Model{ID: 1}, ItemKey: "a", GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-30 * time.Hour)},
				{Model: gorm.Model{ID: 2}, ItemKey: "b", GroupKey: "multi-arch", Outcome: "Rejected", OccurredAt: now.Add(-30 * time.Hour)},
				{Model: gorm.Model{ID: 3}, ItemKey: "c", GroupKey: "multi-arch", Outcome: "Rejected", OccurredAt: now.Add(-2 * time.Hour)},
				{Model: gorm.Model{ID: 4}, ItemKey: "d", GroupKey: "multi-arch", Outcome: "Rejected", OccurredAt: now.Add(-time.Hour)},
				{Model: gorm.Model{ID: 5}, ItemKey: "e", GroupKey: "multi-arch", Outcome: "Rejected", OccurredAt: now.Add(-200 * time.Hour)},
			},
			settings: payloadv1.Settings{
				Window: "24h", MinAccepted: 1, RecentPayloads: 2,
				Streams: []payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
					{ReleaseController: "amd64", Name: "multi-arch", Window: "168h"},
				},
			},
			wantNotDropped: []uint{2},
			wantDropped:    []uint{5},
		},
		{
			name: "inherits global window for stream without override",
			items: []types.SLOWorkspaceItem{
				{Model: gorm.Model{ID: 5}, ItemKey: "e", GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-time.Hour)},
				{Model: gorm.Model{ID: 6}, ItemKey: "f", GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-12 * time.Hour)},
			},
			settings: payloadv1.Settings{
				Window: "24h", MinAccepted: 1, RecentPayloads: 1,
				Streams: []payloadv1.Stream{
					{ReleaseController: "amd64", Name: "nightly"},
				},
			},
			wantNotDropped: []uint{6},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.settings)
			require.NoError(t, err)
			settings, err := payloadv1.ParseSettings(raw)
			require.NoError(t, err)
			drop := payloadv1.PruneIDs(now, settings, tt.items)
			for _, id := range tt.wantNotDropped {
				assert.NotContains(t, drop, id, "item %d within its stream window should be kept", id)
			}
			for _, id := range tt.wantDropped {
				assert.Contains(t, drop, id, "item %d outside its stream window should be dropped", id)
			}
		})
	}
}

func TestPruneAndDisplay(t *testing.T) {
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	items := []types.SLOWorkspaceItem{
		{Model: gorm.Model{ID: 1}, ItemKey: "a", GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-1 * time.Hour)},
		{Model: gorm.Model{ID: 2}, ItemKey: "b", GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-2 * time.Hour)},
		{Model: gorm.Model{ID: 3}, ItemKey: "c", GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(-48 * time.Hour)},
		{Model: gorm.Model{ID: 4}, ItemKey: "d", GroupKey: "nightly", Outcome: "Rejected", OccurredAt: now.Add(-72 * time.Hour)},
		{Model: gorm.Model{ID: 5}, ItemKey: "e", GroupKey: "removed", Outcome: "Accepted", OccurredAt: now.Add(-48 * time.Hour)},
		{Model: gorm.Model{ID: 6}, ItemKey: "f", GroupKey: "removed", Outcome: "Rejected", OccurredAt: now.Add(-1 * time.Hour)},
	}
	settings := payloadv1.Settings{
		Window: "24h", MinAccepted: 1, RecentPayloads: 2,
		Streams: []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly"}},
	}
	ws := &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion}
	raw, err := json.Marshal(settings)
	require.NoError(t, err)
	ws.Spec = raw

	drop, err := PruneIDs(now, ws, items)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{4, 5}, drop)

	futureAccepted := types.SLOWorkspaceItem{
		Model: gorm.Model{ID: 7}, ItemKey: "future", GroupKey: "nightly", Outcome: "Accepted", OccurredAt: now.Add(time.Hour),
	}
	withFuture := append([]types.SLOWorkspaceItem{futureAccepted}, items...)
	futureSettings := settings
	futureSettings.RecentPayloads = 1
	futureRaw, err := json.Marshal(futureSettings)
	require.NoError(t, err)
	futureWS := &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion, Spec: futureRaw}
	futureDrop, err := PruneIDs(now, futureWS, withFuture)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{4, 5}, futureDrop)

	shuffled := append([]types.SLOWorkspaceItem(nil), items...)
	for i, j := 0, len(shuffled)-1; i < j; i, j = i+1, j-1 {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	}
	display := payloadv1.DisplayItems(settings, shuffled)
	require.Len(t, display, 2)
	assert.Equal(t, uint(1), display[0].ID)
	assert.Equal(t, uint(2), display[1].ID)

	same := now.Add(-time.Hour)
	tieSettings := payloadv1.Settings{
		Window: "24h", MinAccepted: 1, RecentPayloads: 2,
		Streams: []payloadv1.Stream{
			{ReleaseController: "amd64", Name: "nightly"},
			{ReleaseController: "amd64", Name: "ci"},
		},
	}
	tied := []types.SLOWorkspaceItem{
		{Model: gorm.Model{ID: 2}, ItemKey: "low", GroupKey: "nightly", OccurredAt: same},
		{Model: gorm.Model{ID: 1}, ItemKey: "other", GroupKey: "ci", OccurredAt: now.Add(-time.Minute)},
		{Model: gorm.Model{ID: 8}, ItemKey: "high", GroupKey: "nightly", OccurredAt: same},
		{Model: gorm.Model{ID: 4}, ItemKey: "newest", GroupKey: "nightly", OccurredAt: now},
	}
	ordered := payloadv1.DisplayItems(tieSettings, tied)
	require.Len(t, ordered, 3)
	assert.Equal(t, []uint{4, 8, 1}, []uint{ordered[0].ID, ordered[1].ID, ordered[2].ID})
}

func TestPruneAndDisplayPending(t *testing.T) {
	now := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	settings := payloadv1.Settings{
		Window: "24h", MinAccepted: 1, RecentPayloads: 2,
		Streams: []payloadv1.Stream{
			{ReleaseController: "amd64", Name: "nightly"},
			{ReleaseController: "amd64", Name: "ci"},
		},
	}
	row := func(id uint, stream, outcome string, offset time.Duration) types.SLOWorkspaceItem {
		return types.SLOWorkspaceItem{
			Model: gorm.Model{ID: id}, GroupKey: stream, Outcome: outcome, OccurredAt: now.Add(offset),
		}
	}
	lowerIDPending := row(1, "nightly", payloadv1.OutcomePending, -30*time.Hour)
	latestRejected := row(2, "nightly", payloadv1.OutcomeRejected, -31*time.Hour)
	previousRejected := row(3, "nightly", payloadv1.OutcomeRejected, -32*time.Hour)
	oldRejected := row(4, "nightly", payloadv1.OutcomeRejected, -33*time.Hour)
	oldAccepted := row(5, "nightly", payloadv1.OutcomeAccepted, -34*time.Hour)
	higherIDPending := row(6, "nightly", payloadv1.OutcomePending, -30*time.Hour)
	oldPending := row(7, "nightly", payloadv1.OutcomePending, -36*time.Hour)
	stalePendingOnly := row(8, "ci", payloadv1.OutcomePending, -48*time.Hour)
	unwatchedPending := row(9, "removed", payloadv1.OutcomePending, -30*time.Hour)
	inWindowCompleted := row(10, "nightly", payloadv1.OutcomeRejected, -time.Hour)
	inWindowPending := row(11, "nightly", payloadv1.OutcomePending, -2*time.Hour)
	equalTimePending := row(12, "nightly", payloadv1.OutcomePending, -time.Hour)
	futurePending := row(13, "nightly", payloadv1.OutcomePending, time.Hour)

	for _, test := range []struct {
		name   string
		recent int
		items  []types.SLOWorkspaceItem
		drop   []uint
		shown  []uint
	}{
		{
			name:   "higher ID wins pending tie without using a completed slot",
			recent: 2,
			items: []types.SLOWorkspaceItem{
				lowerIDPending, latestRejected, previousRejected, oldRejected, oldAccepted,
				higherIDPending, oldPending, stalePendingOnly, unwatchedPending,
			},
			drop:  []uint{lowerIDPending.ID, oldRejected.ID, oldPending.ID, unwatchedPending.ID},
			shown: []uint{higherIDPending.ID, latestRejected.ID, previousRejected.ID, stalePendingOnly.ID},
		},
		{
			name:   "stale pending-only row is retained and displayed outside the window",
			recent: 2,
			items:  []types.SLOWorkspaceItem{stalePendingOnly},
			shown:  []uint{stalePendingOnly.ID},
		},
		{
			name:   "completed history keeps the legacy display cap",
			recent: 2,
			items:  []types.SLOWorkspaceItem{latestRejected, previousRejected, oldRejected, oldAccepted},
			drop:   []uint{oldRejected.ID},
			shown:  []uint{latestRejected.ID, previousRejected.ID},
		},
		{
			name:   "only the newest pending row displays despite older pending being retained",
			recent: 2,
			items:  []types.SLOWorkspaceItem{inWindowPending, futurePending, inWindowCompleted},
			shown:  []uint{futurePending.ID, inWindowCompleted.ID},
		},
		{
			name:   "superseded pending row is retained but hidden within the window",
			recent: 2,
			items:  []types.SLOWorkspaceItem{inWindowPending, inWindowCompleted},
			shown:  []uint{inWindowCompleted.ID},
		},
		{
			name:   "superseded pending row is pruned outside the window",
			recent: 2,
			items:  []types.SLOWorkspaceItem{higherIDPending, inWindowCompleted},
			drop:   []uint{higherIDPending.ID},
			shown:  []uint{inWindowCompleted.ID},
		},
		{
			name:   "completed row wins timestamp tie despite its lower ID",
			recent: 2,
			items:  []types.SLOWorkspaceItem{equalTimePending, inWindowCompleted},
			shown:  []uint{inWindowCompleted.ID},
		},
		{
			name:   "future pending row displays with one completed slot",
			recent: 1,
			items:  []types.SLOWorkspaceItem{futurePending, latestRejected, previousRejected},
			drop:   []uint{previousRejected.ID},
			shown:  []uint{futurePending.ID, latestRejected.ID},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings := settings
			settings.RecentPayloads = test.recent
			assert.ElementsMatch(t, test.drop, payloadv1.PruneIDs(now, settings, test.items))
			var shown []uint
			for _, item := range payloadv1.DisplayItems(settings, test.items) {
				shown = append(shown, item.ID)
			}
			assert.Equal(t, test.shown, shown)
		})
	}
}

func TestRejectedAwaitingAnalysis(t *testing.T) {
	now := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	settings := payloadv1.Settings{
		Window: "24h", MinAccepted: 1, RecentPayloads: 1,
		Streams: []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly"}},
	}
	awaitingDetails := json.RawMessage(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":"Pending","jobs":[]}`)
	plainDetails := json.RawMessage(`{"payload_url":"https://example.test","jobs":[]}`)
	row := func(id uint, stream, outcome string, offset time.Duration, details json.RawMessage) types.SLOWorkspaceItem {
		return types.SLOWorkspaceItem{
			Model: gorm.Model{ID: id}, Kind: payloadv1.Kind, ItemKey: fmt.Sprintf("tag-%d", id), GroupKey: stream,
			Outcome: outcome, OccurredAt: now.Add(offset), Details: details,
		}
	}
	newerInFlight := row(1, "nightly", payloadv1.OutcomePending, -40*time.Minute, plainDetails)
	newerFinished := row(1, "nightly", payloadv1.OutcomeAccepted, -40*time.Minute, plainDetails)
	olderAwaiting := row(2, "nightly", payloadv1.OutcomePending, -7*time.Hour, awaitingDetails)
	olderCompleted := row(2, "nightly", payloadv1.OutcomeRejected, -7*time.Hour, plainDetails)
	recentRejected := row(3, "nightly", payloadv1.OutcomeRejected, -2*time.Hour, plainDetails)
	oldAccepted := row(4, "nightly", payloadv1.OutcomeAccepted, -10*time.Hour, plainDetails)
	staleAwaiting := row(5, "nightly", payloadv1.OutcomePending, -40*time.Hour, awaitingDetails)
	staleRejected := row(6, "nightly", payloadv1.OutcomeRejected, -36*time.Hour, plainDetails)
	olderInFlight := row(7, "nightly", payloadv1.OutcomePending, -9*time.Hour, plainDetails)
	unwatchedAwaiting := row(8, "removed", payloadv1.OutcomePending, -30*time.Hour, awaitingDetails)
	secondAwaiting := row(9, "nightly", payloadv1.OutcomePending, -8*time.Hour, awaitingDetails)

	for _, test := range []struct {
		name  string
		items []types.SLOWorkspaceItem
		drop  []uint
		shown []uint
	}{
		{
			name:  "older awaiting row shows beside the newer in-flight row without using a completed slot",
			items: []types.SLOWorkspaceItem{newerInFlight, olderAwaiting, recentRejected, oldAccepted},
			shown: []uint{newerInFlight.ID, recentRejected.ID, olderAwaiting.ID},
		},
		{
			name:  "newer nightly finishing first does not hide the awaiting row",
			items: []types.SLOWorkspaceItem{newerFinished, olderAwaiting, recentRejected, oldAccepted},
			shown: []uint{newerFinished.ID, olderAwaiting.ID},
		},
		{
			name:  "awaiting row outside the window is retained and displayed",
			items: []types.SLOWorkspaceItem{recentRejected, staleRejected, staleAwaiting},
			drop:  []uint{staleRejected.ID},
			shown: []uint{recentRejected.ID, staleAwaiting.ID},
		},
		{
			name:  "awaiting row newer than an in-flight row supersedes it",
			items: []types.SLOWorkspaceItem{olderAwaiting, olderInFlight},
			shown: []uint{olderAwaiting.ID},
		},
		{
			name:  "every awaiting row displays",
			items: []types.SLOWorkspaceItem{staleAwaiting, olderAwaiting, secondAwaiting},
			shown: []uint{olderAwaiting.ID, secondAwaiting.ID, staleAwaiting.ID},
		},
		{
			name:  "awaiting row on an unwatched stream follows the global window",
			items: []types.SLOWorkspaceItem{unwatchedAwaiting},
			drop:  []uint{unwatchedAwaiting.ID},
		},
		{
			name:  "completed in place the row uses the normal completed slot",
			items: []types.SLOWorkspaceItem{newerFinished, olderCompleted},
			shown: []uint{newerFinished.ID},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.ElementsMatch(t, test.drop, payloadv1.PruneIDs(now, settings, test.items))
			var shown []uint
			for _, item := range payloadv1.DisplayItems(settings, test.items) {
				shown = append(shown, item.ID)
			}
			assert.Equal(t, test.shown, shown)
		})
	}

	t.Run("awaiting rows outside a stream-specific window are retained and displayed", func(t *testing.T) {
		short := settings
		short.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", Window: "1h"}}
		items := []types.SLOWorkspaceItem{recentRejected, staleRejected, olderAwaiting, staleAwaiting}
		assert.ElementsMatch(t, []uint{staleRejected.ID}, payloadv1.PruneIDs(now, short, items))
		var shown []uint
		for _, item := range payloadv1.DisplayItems(short, items) {
			shown = append(shown, item.ID)
		}
		assert.Equal(t, []uint{recentRejected.ID, olderAwaiting.ID, staleAwaiting.ID}, shown)
	})

	t.Run("awaiting rows do not count toward acceptance", func(t *testing.T) {
		named := types.NamedSLO{Workspace: &types.SLOWorkspace{Kind: payloadv1.Kind}}
		result := payloadv1.Evaluate(now, named, settings, []types.SLOWorkspaceItem{olderAwaiting})
		require.Len(t, result.Streams, 1)
		assert.Zero(t, result.Streams[0].Accepted)
		assert.False(t, result.Met)
	})

	t.Run("AwaitingAnalysis", func(t *testing.T) {
		assert.True(t, payloadv1.AwaitingAnalysis(olderAwaiting))
		assert.False(t, payloadv1.AwaitingAnalysis(newerInFlight))
		assert.False(t, payloadv1.AwaitingAnalysis(row(10, "nightly", payloadv1.OutcomeRejected, 0, awaitingDetails)))
		assert.False(t, payloadv1.AwaitingAnalysis(row(11, "nightly", payloadv1.OutcomePending, 0, json.RawMessage(`{`))))
		assert.False(t, payloadv1.AwaitingAnalysis(row(12, "nightly", payloadv1.OutcomePending, 0, nil)))
	})
}
