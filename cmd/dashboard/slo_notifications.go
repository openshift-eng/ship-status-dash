package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackutilsx"

	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/slo"
	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

type sloSlackSender interface {
	PostMessageContext(context.Context, string, ...slack.MsgOption) (string, string, error)
}

type sloNotificationKey struct {
	team string
	slo  string
}

type sloNotificationSchedule struct {
	cadence time.Duration
	due     time.Time
}

type sloNotifier struct {
	manager   *config.Manager[types.DashboardConfig]
	listItems func(context.Context, string) ([]types.SLOWorkspaceItem, error)
	send      func(context.Context, string, string) error
	baseURL   string
	log       *logrus.Logger
	schedules map[sloNotificationKey]sloNotificationSchedule
}

func newSLONotifier(manager *config.Manager[types.DashboardConfig], listItems func(context.Context, string) ([]types.SLOWorkspaceItem, error), sender sloSlackSender, baseURL string, log *logrus.Logger) *sloNotifier {
	return &sloNotifier{
		manager:   manager,
		listItems: listItems,
		send: func(ctx context.Context, channel, text string) error {
			sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			_, _, err := sender.PostMessageContext(sendCtx, channel, slack.MsgOptionText(text, false),
				slack.MsgOptionDisableLinkUnfurl(), slack.MsgOptionDisableMediaUnfurl())
			return err
		},
		baseURL: strings.TrimRight(baseURL, "/"),
		log:     log,
	}
}

func (notifier *sloNotifier) Start(ctx context.Context) {
	reload := make(chan struct{}, 1)
	notifier.manager.OnUpdate(func(*types.DashboardConfig) {
		select {
		case reload <- struct{}{}:
		default:
		}
	})
	for ctx.Err() == nil {
		next := notifier.runDue(ctx, time.Now(), notifier.manager.Get())
		var tick <-chan time.Time
		var timer *time.Timer
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-reload:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func warnDisabledSLONotifications(log *logrus.Logger, cfg *types.DashboardConfig) {
	for _, team := range cfg.TeamSLOs {
		for _, named := range team.SLOs {
			if named.SlackNotifications != nil {
				log.WithFields(logrus.Fields{"team": team.Team, "slo": named.Name}).Warn("SLO Slack notifications disabled (SLACK_BOT_TOKEN not set)")
			}
		}
	}
}

func (notifier *sloNotifier) runDue(ctx context.Context, now time.Time, cfg *types.DashboardConfig) time.Time {
	var next time.Time
	active := make(map[sloNotificationKey]sloNotificationSchedule)
	for _, team := range cfg.TeamSLOs {
		for _, named := range team.SLOs {
			settings := named.SlackNotifications
			if settings == nil {
				continue
			}
			key := sloNotificationKey{team: team.Team, slo: named.Name}
			schedule, exists := notifier.schedules[key]
			if !exists || schedule.cadence != settings.Cadence {
				schedule = sloNotificationSchedule{cadence: settings.Cadence, due: now.Add(settings.Cadence)}
			} else if !now.Before(schedule.due) && ctx.Err() == nil {
				notifier.notify(ctx, now, team, named)
				schedule.due = now.Add(settings.Cadence)
			}
			active[key] = schedule
			if next.IsZero() || schedule.due.Before(next) {
				next = schedule.due
			}
		}
	}
	notifier.schedules = active
	return next
}

func (notifier *sloNotifier) notify(ctx context.Context, now time.Time, team types.TeamSLOConfig, named types.NamedSLO) {
	settings := named.SlackNotifications
	log := notifier.log.WithFields(logrus.Fields{"team": team.Team, "slo": named.Name})
	post := func(text string) {
		if ctx.Err() == nil {
			if err := notifier.send(ctx, settings.Channel, text); err != nil {
				log.WithError(err).Error("Failed to post SLO notification")
			}
		}
	}
	page := notifier.baseURL + "/team/" + url.PathEscape(team.Team)
	viewLink := fmt.Sprintf("<%s#slo|View %s SLO>", page, slackutilsx.EscapeMessage(team.Team))
	reminder := settings.ReminderMessage
	if reminder == "" {
		reminder = "Payload SLO reminder"
	}
	post(slackutilsx.EscapeMessage(reminder) + " · " + viewLink)

	if ctx.Err() != nil {
		return
	}
	loadCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	items, err := notifier.listItems(loadCtx, team.Team)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			log.WithError(err).Error("Failed to load items for SLO notification")
		}
		return
	}
	evaluations, err := slo.Evaluate(now, &team, items)
	if err != nil {
		log.WithError(err).Error("Failed to evaluate SLO for notification")
		return
	}
	for _, evaluation := range evaluations {
		if evaluation.Name != named.Name || evaluation.Source != payloadv1.Source || len(evaluation.Result) == 0 {
			continue
		}
		var result payloadv1.Result
		if err := json.Unmarshal(evaluation.Result, &result); err != nil {
			log.WithError(err).Error("Failed to decode SLO evaluation for notification")
			return
		}
		breach := settings.BreachMessage
		if breach == "" {
			breach = "Payload SLO breach"
		}
		for _, stream := range result.Streams {
			if stream.Met {
				continue
			}
			target, window := result.Target, result.Window
			if stream.Target != nil {
				target = *stream.Target
			}
			if stream.Window != "" {
				window = stream.Window
			}
			streamLink := fmt.Sprintf("<%s#stream-%s|View stream payloads>", page, url.PathEscape(stream.Key))
			post(fmt.Sprintf("%s: %s. %d accepted in %s (target: at least %d). %s · %s",
				slackutilsx.EscapeMessage(breach), slackutilsx.EscapeMessage(stream.Key), stream.Accepted, window, target.MinAccepted, viewLink, streamLink))
		}
	}
}
