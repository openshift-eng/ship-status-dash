package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/slo"
	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

const sloNotificationTestConfig = `
team_slos:
  - team: patch-manager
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
				accepted("patch-manager", "patch-multi", due.Add(-13*time.Hour)),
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
		{name: "passing streams only get the reminder", add: []types.SLOWorkspaceItem{accepted("patch-manager", "patch-multi", due)}},
		{name: "unavailable data only gets the reminder", unavailable: true},
		{name: "unavailable evaluation only gets the reminder", invalidSpec: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := notificationConfig(t)
			ctx := t.Context()
			repo := &repositories.MockSLOWorkspaceRepository{Items: []types.SLOWorkspaceItem{
				accepted("patch-manager", "patch-multi", due.Add(-time.Hour)),
			}}
			if !tt.patchMiss {
				repo.Items = append(repo.Items, accepted("patch-manager", "patch", due.Add(-time.Hour)))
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

			assert.Empty(t, cmp.Diff(due, notifier.runDue(ctx, start, cfg)), "first due (-want +got)")
			assert.Empty(t, cmp.Diff(due, notifier.runDue(ctx, due.Add(-time.Second), cfg)), "early tick (-want +got)")
			assert.Empty(t, sent)
			assert.Empty(t, cmp.Diff(due.Add(2*time.Hour), notifier.runDue(ctx, due, cfg)), "next due (-want +got)")
			const link string = "<https://dashboard.example.test/team/patch-manager#slo|View patch-manager SLO>"
			want := []string{"Review patches &lt;today&gt; · " + link}
			for _, result := range tt.wantBreaches {
				want = append(want, fmt.Sprintf("Patch target missed: %s. %s. %s · <https://dashboard.example.test/team/patch-manager#stream-%s|View stream payloads>", result.stream, result.observation, link, result.stream))
			}
			notifier.runDue(ctx, due, cfg)
			assert.Empty(t, cmp.Diff(want, sent), "messages (-want +got)")
		})
	}
}

func TestSLONotificationScheduleReload(t *testing.T) {
	cfg := notificationConfig(t)
	ctx := t.Context()
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	notifier := sloNotifier{log: logrus.New()}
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

func TestSLONotificationSchedulesAreIndependent(t *testing.T) {
	cfg := notificationConfig(t)
	trt := &cfg.TeamSLOs[1].SLOs[0]
	trt.Name = cfg.TeamSLOs[0].SLOs[0].Name
	trt.SlackNotifications = &types.SLOSlackNotifications{Channel: "CTRT", Cadence: 3 * time.Hour}
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var channels []string
	notifier := sloNotifier{
		log: logrus.New(),
		send: func(_ context.Context, channel, _ string) error {
			channels = append(channels, channel)
			return errors.New("Slack rejected the message")
		},
		listItems: func(context.Context, string) ([]types.SLOWorkspaceItem, error) {
			return nil, errors.New("workspace unavailable")
		},
	}
	var next []time.Time
	for _, offset := range []time.Duration{0, 2 * time.Hour, 2*time.Hour + time.Minute, 3 * time.Hour} {
		next = append(next, notifier.runDue(t.Context(), start.Add(offset), cfg))
	}
	want := []time.Time{start.Add(2 * time.Hour), start.Add(3 * time.Hour), start.Add(3 * time.Hour), start.Add(4 * time.Hour)}
	assert.Empty(t, cmp.Diff(want, next), "next due times (-want +got)")
	assert.Empty(t, cmp.Diff([]string{"C123TEST", "CTRT"}, channels), "destination channels (-want +got)")
}

func TestWarnDisabledSLONotifications(t *testing.T) {
	var logs bytes.Buffer
	log := logrus.New()
	log.SetOutput(&logs)
	log.SetFormatter(&logrus.JSONFormatter{DisableTimestamp: true})

	warnDisabledSLONotifications(log, notificationConfig(t))

	assert.JSONEq(t, `{
		"level": "warning",
		"msg": "SLO Slack notifications disabled (SLACK_BOT_TOKEN not set)",
		"team": "patch-manager",
		"slo": "accepted-patches"
	}`, logs.String())
}

func TestSLONotificationSendFailureWaitsForNextCadence(t *testing.T) {
	var logs bytes.Buffer
	log := logrus.New()
	log.SetOutput(&logs)
	log.SetFormatter(&logrus.JSONFormatter{DisableTimestamp: true})
	cfg := notificationConfig(t)
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	due := start.Add(2 * time.Hour)
	next := due.Add(2 * time.Hour)
	var attempts []string
	notifier := newSLONotifier(nil, func(context.Context, string) ([]types.SLOWorkspaceItem, error) {
		return []types.SLOWorkspaceItem{
			{Kind: payloadv1.Kind, GroupKey: "patch", Outcome: payloadv1.OutcomeAccepted, OccurredAt: start},
			{Kind: payloadv1.Kind, GroupKey: "patch-multi", Outcome: payloadv1.OutcomeAccepted, OccurredAt: start},
			{Kind: payloadv1.Kind, GroupKey: "patch-multi", Outcome: payloadv1.OutcomeAccepted, OccurredAt: start.Add(time.Minute)},
		}, nil
	}, notificationSenderFunc(func(_ context.Context, channel string, _ ...slack.MsgOption) (string, string, error) {
		attempts = append(attempts, channel)
		if len(attempts) == 1 {
			return "", "", errors.New("Slack rejected the message")
		}
		return channel, "", nil
	}), "https://dashboard.example.test", log)

	assert.Equal(t, due, notifier.runDue(t.Context(), start, cfg))
	assert.Empty(t, attempts, "attempts before the first due time")
	assert.Equal(t, next, notifier.runDue(t.Context(), due, cfg))
	assert.Equal(t, next, notifier.runDue(t.Context(), next.Add(-time.Second), cfg))
	assert.Empty(t, cmp.Diff([]string{"C123TEST"}, attempts), "attempts before the next cadence (-want +got)")
	assert.Equal(t, next.Add(2*time.Hour), notifier.runDue(t.Context(), next, cfg))
	assert.Empty(t, cmp.Diff([]string{"C123TEST", "C123TEST"}, attempts), "attempts at the next cadence (-want +got)")
	assert.JSONEq(t, `{
		"level": "error",
		"msg": "Failed to post SLO notification",
		"error": "Slack rejected the message",
		"team": "patch-manager",
		"slo": "accepted-patches"
	}`, logs.String())
}

type notificationSenderFunc func(context.Context, string, ...slack.MsgOption) (string, string, error)

func (send notificationSenderFunc) PostMessageContext(ctx context.Context, channel string, options ...slack.MsgOption) (string, string, error) {
	return send(ctx, channel, options...)
}

func TestSLONotifierStartReloadAndCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.yaml")
	initial := strings.Replace(sloNotificationTestConfig, "cadence: 2h", "cadence: 2m", 1)
	require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))
	synctest.Test(t, func(t *testing.T) {
		log := logrus.New()
		manager, err := config.NewManager(path, func(path string) (*types.DashboardConfig, error) {
			return loadAndValidateConfig(log, path)
		}, log, 10*time.Second)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.NoError(t, manager.Watch(ctx))
		var channels []string
		sender := notificationSenderFunc(func(_ context.Context, channel string, _ ...slack.MsgOption) (string, string, error) {
			channels = append(channels, channel)
			return channel, "", nil
		})
		loads := 0
		loadItems := func(ctx context.Context, _ string) ([]types.SLOWorkspaceItem, error) {
			loads++
			if loads == 1 {
				return nil, errors.New("workspace unavailable")
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		notifier := newSLONotifier(manager, loadItems, sender, "https://dashboard.example.test/", log)
		done := make(chan struct{})
		go func() {
			notifier.Start(ctx)
			close(done)
		}()
		synctest.Wait()
		time.Sleep(2*time.Minute - time.Second)
		synctest.Wait()
		require.Empty(t, cmp.Diff([]string(nil), channels), "destinations before first due time (-want +got)")
		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, cmp.Diff([]string{"C123TEST"}, channels), "pre-reload destination (-want +got)")

		reloaded := strings.NewReplacer("cadence: 2m", "cadence: 1m", "C123TEST", "CRELOAD").Replace(initial)
		require.NoError(t, os.WriteFile(path, []byte(reloaded), 0o600))
		time.Sleep(69 * time.Second)
		synctest.Wait()
		require.Empty(t, cmp.Diff([]string{"C123TEST"}, channels), "destinations before reloaded due time (-want +got)")
		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, cmp.Diff([]string{"C123TEST", "CRELOAD"}, channels), "reload destinations (-want +got)")
		require.Equal(t, 2, loads, "workspace loads before cancellation")
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("notifier did not stop while loading workspace items")
		}
	})
}

func TestValidateSlackNotifications(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*types.NamedSLO)
		want   string
	}{
		{name: "omitted", change: func(named *types.NamedSLO) { named.SlackNotifications = nil }},
		{name: "blank channel", change: func(named *types.NamedSLO) { named.SlackNotifications.Channel = " " }, want: "channel is required"},
		{name: "padded channel", change: func(named *types.NamedSLO) { named.SlackNotifications.Channel = " C123TEST " }, want: "channel must not have leading or trailing whitespace"},
		{name: "zero cadence", change: func(named *types.NamedSLO) { named.SlackNotifications.Cadence = 0 }, want: "cadence must be at least 1m"},
		{name: "below minimum cadence", change: func(named *types.NamedSLO) { named.SlackNotifications.Cadence = time.Minute - time.Nanosecond }, want: "cadence must be at least 1m"},
		{name: "minimum cadence", change: func(named *types.NamedSLO) { named.SlackNotifications.Cadence = time.Minute }},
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
