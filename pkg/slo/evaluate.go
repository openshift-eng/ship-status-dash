package slo

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	v1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

// Evaluation is one named SLO result. Result is the evaluator-specific document.
type Evaluation struct {
	Name        string          `json:"name"`
	DisplayName string          `json:"display_name"`
	Source      string          `json:"source"`
	Met         bool            `json:"met"`
	Result      json.RawMessage `json:"result,omitempty"`
}

func isPayloadEvaluation(named types.NamedSLO) bool {
	ws := named.Workspace
	return ws != nil && named.Source == v1.Source && ws.Kind == v1.Kind && ws.SchemaVersion == v1.SchemaVersion
}

// ValidateSlackNotifications checks that opt-in notifications have a usable evaluation and schedule.
func ValidateSlackNotifications(cfg *types.DashboardConfig) error {
	for _, team := range cfg.TeamSLOs {
		for _, named := range team.SLOs {
			settings := named.SlackNotifications
			if settings == nil {
				continue
			}
			switch {
			case !isPayloadEvaluation(named):
				return fmt.Errorf("team %q slo %q: slack_notifications requires a payload_acceptance SLO with a payload_streams v1 workspace", team.Team, named.Name)
			case strings.TrimSpace(settings.Channel) == "":
				return fmt.Errorf("team %q slo %q: slack_notifications.channel is required", team.Team, named.Name)
			case settings.Cadence <= 0:
				return fmt.Errorf("team %q slo %q: slack_notifications.cadence must be positive", team.Team, named.Name)
			}
		}
	}
	return nil
}

// Evaluate returns results for known sources on this team. Unknown sources are omitted.
func Evaluate(now time.Time, team *types.TeamSLOConfig, items []types.SLOWorkspaceItem) ([]Evaluation, error) {
	if team == nil {
		return []Evaluation{}, nil
	}
	var out []Evaluation
	for _, named := range team.SLOs {
		if !isPayloadEvaluation(named) {
			continue
		}
		settings, err := v1.ParseSettings(named.Workspace.Spec)
		if err != nil {
			return nil, fmt.Errorf("slo %q: %w", named.Name, err)
		}
		result := v1.Evaluate(now, named, settings, items)
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		out = append(out, Evaluation{
			Name:        named.Name,
			DisplayName: named.DisplayName,
			Source:      named.Source,
			Met:         result.Met,
			Result:      raw,
		})
	}
	if out == nil {
		out = []Evaluation{}
	}
	return out, nil
}
