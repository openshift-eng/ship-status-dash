package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/slo"
	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

const sloNotificationTestConfig = `
team_slos:
  - team: Patch Manager
    owners: [{user: patch-owner}]
    slo_components: []
    slos:
      - name: accepted-patches
        source: payload_acceptance
        slack_notifications:
          cadence: 2h
          channel: C123TEST
          reminder_message: Review patches <today>
          breach_message: Patch target missed
        workspace:
          kind: payload_streams
          schema_version: 1
          window: 24h
          min_accepted: 1
          recent_payloads: 2
          streams:
            - {release_controller: amd64, name: patch}
            - {release_controller: multi, name: patch-multi, window: 12h, min_accepted: 2}
  - team: TRT
    owners: [{user: trt-owner}]
    slos:
      - name: accepted-nightlies
        source: payload_acceptance
        workspace:
          kind: payload_streams
          schema_version: 1
          window: 24h
          min_accepted: 1
          recent_payloads: 2
          streams:
            - {release_controller: amd64, name: nightly}
`

func notificationConfig(t *testing.T) *types.DashboardConfig {
	t.Helper()
	var cfg types.DashboardConfig
	require.NoError(t, yaml.Unmarshal([]byte(sloNotificationTestConfig), &cfg))
	require.NoError(t, cfg.ValidateTeamSLOs(slo.KnownWorkspace, slo.ValidateSettings))
	require.NoError(t, slo.ValidateSlackNotifications(&cfg))
	return &cfg
}

func TestScheduledSLONotifications(t *testing.T) {
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	due := start.Add(2 * time.Hour)
	accepted := func(team, stream string, at time.Time) types.SLOWorkspaceItem {
		return types.SLOWorkspaceItem{Team: team, Kind: payloadv1.Kind, SchemaVersion: 1,
			GroupKey: stream, Outcome: payloadv1.OutcomeAccepted, OccurredAt: at}
	}
	for _, tt := range []struct {
		name         string
		add          []types.SLOWorkspaceItem
		patchMiss    bool
		unavailable  bool
		invalidSpec  bool
		wantBreaches []struct{ stream, observation string }
	}{
		{
			name: "breach uses evaluated stream override and excludes TRT data",
			add: []types.SLOWorkspaceItem{
				accepted("Patch Manager", "patch-multi", due.Add(-13*time.Hour)),
				accepted("TRT", "patch-multi", due),
			},
			wantBreaches: []struct{ stream, observation string }{{"patch-multi", "1 accepted in 12h (target: at least 2)"}},
		},
		{
			name:      "each missed stream gets its own alert including a zero result",
			patchMiss: true,
			wantBreaches: []struct{ stream, observation string }{
				{"patch", "0 accepted in 24h (target: at least 1)"},
				{"patch-multi", "1 accepted in 12h (target: at least 2)"},
			},
		},
		{name: "passing streams only get the reminder", add: []types.SLOWorkspaceItem{accepted("Patch Manager", "patch-multi", due)}},
		{name: "unavailable data only gets the reminder", unavailable: true},
		{name: "unavailable evaluation only gets the reminder", invalidSpec: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := notificationConfig(t)
			ctx := context.Background()
			repo := &repositories.MockSLOWorkspaceRepository{Items: []types.SLOWorkspaceItem{
				accepted("Patch Manager", "patch-multi", due.Add(-time.Hour)),
			}}
			if !tt.patchMiss {
				repo.Items = append(repo.Items, accepted("Patch Manager", "patch", due.Add(-time.Hour)))
			}
			repo.Items = append(repo.Items, tt.add...)
			if tt.unavailable {
				repo.ListErr = errors.New("storage unavailable")
			}
			if tt.invalidSpec {
				cfg.TeamSLOs[0].SLOs[0].Workspace.Spec = nil
			}
			var sent []string
			notifier := sloNotifier{
				listItems: repo.ListByTeam,
				baseURL:   "https://dashboard.example.test",
				log:       logrus.New(),
				send: func(_ context.Context, channel, text string) error {
					assert.Equal(t, "C123TEST", channel)
					sent = append(sent, text)
					return nil
				},
			}

			assert.Equal(t, due, notifier.runDue(ctx, start, cfg))
			assert.Equal(t, due, notifier.runDue(ctx, due.Add(-time.Second), cfg))
			assert.Empty(t, sent)
			assert.Equal(t, due.Add(2*time.Hour), notifier.runDue(ctx, due, cfg))
			require.Len(t, sent, 1+len(tt.wantBreaches))
			assert.Equal(t, "Review patches &lt;today&gt; · <https://dashboard.example.test/team/Patch%20Manager#slo|View Patch Manager SLO>", sent[0])
			for index, result := range tt.wantBreaches {
				message := sent[index+1]
				assert.Contains(t, message, "Patch target missed: "+result.stream+". "+result.observation)
				assert.Contains(t, message, "/team/Patch%20Manager#slo|")
				assert.Contains(t, message, "/team/Patch%20Manager#stream-"+result.stream+"|")
			}
			notifier.runDue(ctx, due, cfg)
			assert.Len(t, sent, 1+len(tt.wantBreaches))
		})
	}
}

func TestSLONotificationScheduleReload(t *testing.T) {
	cfg := notificationConfig(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	notifier := sloNotifier{}
	assert.Equal(t, start.Add(2*time.Hour), notifier.runDue(ctx, start, cfg))
	settings := cfg.TeamSLOs[0].SLOs[0].SlackNotifications
	settings.Channel = "CNEW"
	assert.Equal(t, start.Add(2*time.Hour), notifier.runDue(ctx, start.Add(time.Minute), cfg))
	settings.Cadence = time.Hour
	assert.Equal(t, start.Add(time.Hour+time.Minute), notifier.runDue(ctx, start.Add(time.Minute), cfg))
	cfg.TeamSLOs[0].SLOs[0].SlackNotifications = nil
	assert.True(t, notifier.runDue(ctx, start.Add(2*time.Minute), cfg).IsZero())
	assert.Empty(t, notifier.schedules)
}

func TestValidateSlackNotifications(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*types.NamedSLO)
		want   string
	}{
		{name: "omitted", change: func(named *types.NamedSLO) { named.SlackNotifications = nil }},
		{name: "blank channel", change: func(named *types.NamedSLO) { named.SlackNotifications.Channel = " " }, want: "channel is required"},
		{name: "zero cadence", change: func(named *types.NamedSLO) { named.SlackNotifications.Cadence = 0 }, want: "cadence must be positive"},
		{name: "unsupported version", change: func(named *types.NamedSLO) { named.Workspace.SchemaVersion++ }, want: "requires a payload_acceptance SLO"},
		{name: "unknown evaluator", change: func(named *types.NamedSLO) { named.Source = "unknown" }, want: "requires a payload_acceptance SLO"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := notificationConfig(t)
			tt.change(&cfg.TeamSLOs[0].SLOs[0])
			err := slo.ValidateSlackNotifications(cfg)
			if tt.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.want)
			}
		})
	}
}
