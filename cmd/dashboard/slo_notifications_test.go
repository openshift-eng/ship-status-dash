package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

const notificationConfigPath = "testdata/slo-notifications.yaml"

func notificationConfig(t *testing.T) *types.DashboardConfig {
	t.Helper()
	cfg, err := loadAndValidateConfig(logrus.New(), notificationConfigPath)
	require.NoError(t, err)
	return cfg
}

func acceptedNotificationItem(team, stream string, at time.Time) types.SLOWorkspaceItem {
	return types.SLOWorkspaceItem{Team: team, Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion,
		GroupKey: stream, Outcome: payloadv1.OutcomeAccepted, OccurredAt: at}
}

func TestSLONotificationMessages(t *testing.T) {
	due := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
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
				acceptedNotificationItem("patch-manager", "patch-multi", due.Add(-13*time.Hour)),
				acceptedNotificationItem("TRT", "patch-multi", due),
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
		{name: "passing streams only get the reminder", add: []types.SLOWorkspaceItem{acceptedNotificationItem("patch-manager", "patch-multi", due)}},
		{name: "unavailable data only gets the reminder", unavailable: true},
		{name: "unavailable evaluation only gets the reminder", invalidSpec: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			team := notificationConfig(t).TeamSLOs[0]
			named := team.SLOs[0]
			repo := &repositories.MockSLOWorkspaceRepository{Items: []types.SLOWorkspaceItem{
				acceptedNotificationItem("patch-manager", "patch-multi", due.Add(-time.Hour)),
			}}
			if !tt.patchMiss {
				repo.Items = append(repo.Items, acceptedNotificationItem("patch-manager", "patch", due.Add(-time.Hour)))
			}
			repo.Items = append(repo.Items, tt.add...)
			if tt.unavailable {
				repo.ListErr = errors.New("storage unavailable")
			}
			if tt.invalidSpec {
				named.Workspace.Spec = nil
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

			const link string = "<https://dashboard.example.test/team/patch-manager#slo|View patch-manager SLO>"
			want := []string{"Review patches &lt;today&gt; · " + link}
			for _, result := range tt.wantBreaches {
				want = append(want, fmt.Sprintf("Patch target missed: %s. %s. %s · <https://dashboard.example.test/team/patch-manager#stream-%s|View stream payloads>", result.stream, result.observation, link, result.stream))
			}
			notifier.notify(t.Context(), due, team, named)
			assert.Empty(t, cmp.Diff(want, sent), "messages (-want +got)")
		})
	}
}

func TestSLONotificationSchedules(t *testing.T) {
	start := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	type tick struct {
		offset      time.Duration
		wantNext    time.Duration
		wantChannel string
	}
	for _, tt := range []struct {
		name         string
		enableTRT    bool
		firstSendErr error
		ticks        []tick
	}{
		{
			name:      "same SLO name on different teams has independent schedules",
			enableTRT: true,
			ticks: []tick{
				{wantNext: 2 * time.Hour},
				{offset: 2 * time.Hour, wantNext: 3 * time.Hour, wantChannel: "C123TEST"},
				{offset: 2*time.Hour + time.Minute, wantNext: 3 * time.Hour},
				{offset: 3 * time.Hour, wantNext: 4 * time.Hour, wantChannel: "CTRT"},
			},
		},
		{
			name:         "failed send waits for the next cadence",
			firstSendErr: errors.New("Slack rejected the message"),
			ticks: []tick{
				{wantNext: 2 * time.Hour},
				{offset: 2 * time.Hour, wantNext: 4 * time.Hour, wantChannel: "C123TEST"},
				{offset: 4*time.Hour - time.Second, wantNext: 4 * time.Hour},
				{offset: 4 * time.Hour, wantNext: 6 * time.Hour, wantChannel: "C123TEST"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := notificationConfig(t)
			if tt.enableTRT {
				trt := &cfg.TeamSLOs[1].SLOs[0]
				trt.Name = cfg.TeamSLOs[0].SLOs[0].Name
				trt.SlackNotifications = &types.SLOSlackNotifications{Channel: "CTRT", Cadence: 3 * time.Hour}
			}
			repo := &repositories.MockSLOWorkspaceRepository{Items: []types.SLOWorkspaceItem{
				acceptedNotificationItem("patch-manager", "patch", start),
				acceptedNotificationItem("patch-manager", "patch-multi", start),
				acceptedNotificationItem("patch-manager", "patch-multi", start.Add(time.Minute)),
				acceptedNotificationItem("TRT", "nightly", start),
			}}
			var logs bytes.Buffer
			log := logrus.New()
			log.SetOutput(&logs)
			log.SetFormatter(&logrus.JSONFormatter{DisableTimestamp: true})
			var channels []string
			sender := notificationSenderFunc(func(_ context.Context, channel string, _ ...slack.MsgOption) (string, string, error) {
				channels = append(channels, channel)
				if len(channels) == 1 && tt.firstSendErr != nil {
					return "", "", tt.firstSendErr
				}
				return channel, "", nil
			})
			notifier := newSLONotifier(nil, repo.ListByTeam, sender, "https://dashboard.example.test", log)
			for _, tick := range tt.ticks {
				before := len(channels)
				next := notifier.runDue(t.Context(), start.Add(tick.offset), cfg)
				assert.Equal(t, start.Add(tick.wantNext), next, "next due at offset %s", tick.offset)
				if tick.wantChannel == "" {
					assert.Empty(t, channels[before:], "unexpected sends at offset %s", tick.offset)
				} else {
					assert.Equal(t, []string{tick.wantChannel}, channels[before:], "destination at offset %s", tick.offset)
				}
			}
			if tt.firstSendErr != nil {
				assert.JSONEq(t, `{"level":"error","msg":"Failed to post SLO notification","error":"Slack rejected the message","team":"patch-manager","slo":"accepted-patches"}`, logs.String())
			}
		})
	}
}

type notificationSenderFunc func(context.Context, string, ...slack.MsgOption) (string, string, error)

func (send notificationSenderFunc) PostMessageContext(ctx context.Context, channel string, options ...slack.MsgOption) (string, string, error) {
	return send(ctx, channel, options...)
}

func TestSLONotifierStartReloadAndCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dashboard.yaml")
	cfg := notificationConfig(t)
	settings := cfg.TeamSLOs[0].SLOs[0].SlackNotifications
	writeConfig := func(t *testing.T, cadence time.Duration, channel string) {
		t.Helper()
		settings.Cadence = cadence
		settings.Channel = channel
		data, err := yaml.Marshal(cfg)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0o600))
	}
	writeConfig(t, 2*time.Minute, "C123TEST")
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

		writeConfig(t, time.Minute, "CRELOAD")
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
