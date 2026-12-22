package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

func TestLoadAndValidateConfigForValidateOnly(t *testing.T) {
	workspace := &types.SLOWorkspace{
		Kind:          payloadv1.Kind,
		SchemaVersion: payloadv1.SchemaVersion,
		Spec:          []byte(`{"window":"24h","min_accepted":1,"recent_payloads":2,"streams":[{"release_controller":"amd64","name":"nightly"}]}`),
	}
	tests := []struct {
		name     string
		config   *types.DashboardConfig
		wantErrs []error
	}{
		{
			name: "valid config",
			config: &types.DashboardConfig{
				Components: []*types.Component{
					{
						Name:        "Test Component",
						Description: "A test component",
						Subcomponents: []types.SubComponent{
							{
								Name:        "Sub1",
								Description: "A sub-component",
							},
						},
						Owners: []types.Owner{
							{User: "developer"},
						},
					},
				},
			},
		},
		{
			name: "duplicate component and sub-component slugs after normalization",
			config: &types.DashboardConfig{Components: []*types.Component{
				{Name: "Test Component", Owners: []types.Owner{{User: "developer"}}, Subcomponents: []types.SubComponent{{Name: "Shared Name"}, {Name: "shared-name"}}},
				{Name: "test-component", Owners: []types.Owner{{User: "developer"}}},
			}},
			wantErrs: []error{errors.New(`duplicate component slug "test-component"`), errors.New(`duplicate sub-component slug "shared-name" in component "Test Component"`)},
		},
		{
			name: "matching sub-component slugs in different components are valid",
			config: &types.DashboardConfig{Components: []*types.Component{
				{Name: "First", Owners: []types.Owner{{User: "developer"}}, Subcomponents: []types.SubComponent{{Name: "Shared Name"}}},
				{Name: "Second", Owners: []types.Owner{{User: "developer"}}, Subcomponents: []types.SubComponent{{Name: "shared-name"}}},
			}},
		},
		{
			name: "invalid config missing owner",
			config: &types.DashboardConfig{
				Components: []*types.Component{
					{
						Name:        "Test Component",
						Description: "A test component",
						Subcomponents: []types.SubComponent{
							{
								Name:        "Sub1",
								Description: "A sub-component",
							},
						},
					},
				},
			},
			wantErrs: []error{errors.New("component must have at least one owner")},
		},
		{
			name:     "invalid YAML",
			config:   nil,
			wantErrs: []error{errors.New("yaml:")},
		},
		{
			name: "reports all errors",
			config: &types.DashboardConfig{
				Components: []*types.Component{
					{
						Name:        "Missing Owner A",
						Description: "No owner",
						Subcomponents: []types.SubComponent{
							{Name: "Sub1", Tags: []string{"nonexistent-tag"}},
						},
					},
					{
						Name:        "Missing Owner B",
						Description: "Also no owner",
						Subcomponents: []types.SubComponent{
							{Name: "Sub2"},
						},
					},
				},
			},
			wantErrs: []error{
				errors.New("Missing Owner A"),
				errors.New("Missing Owner B"),
				errors.New("nonexistent-tag"),
			},
		},
		{
			name: "reports all Slack notification errors",
			config: &types.DashboardConfig{TeamSLOs: []types.TeamSLOConfig{
				{
					Team:   "patch-manager",
					Owners: []types.Owner{{User: "patch-owner"}},
					SLOs: []types.NamedSLO{{
						Name:               "accepted-patches",
						Source:             payloadv1.Source,
						Workspace:          workspace,
						SlackNotifications: &types.SLOSlackNotifications{Cadence: time.Nanosecond, Channel: " C123TEST "},
					}},
				},
				{
					Team:   "TRT",
					Owners: []types.Owner{{User: "trt-owner"}},
					SLOs: []types.NamedSLO{{
						Name:               "accepted-nightlies",
						Source:             "unknown",
						Workspace:          workspace,
						SlackNotifications: &types.SLOSlackNotifications{Cadence: time.Minute, Channel: "CTRT"},
					}},
				},
			}},
			wantErrs: []error{
				errors.New(`team "patch-manager" slo "accepted-patches": slack_notifications.channel must not have leading or trailing whitespace`),
				errors.New(`team "patch-manager" slo "accepted-patches": slack_notifications.cadence must be at least 1m`),
				errors.New(`team "TRT" slo "accepted-nightlies": slack_notifications requires a payload_acceptance SLO`),
			},
		},
	}

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")

			var content []byte
			if tt.config == nil {
				content = []byte(`{{{not yaml`)
			} else {
				var err error
				content, err = yaml.Marshal(tt.config)
				if err != nil {
					t.Fatalf("marshal config: %v", err)
				}
			}

			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}

			_, err := loadAndValidateConfig(log, path)
			if len(tt.wantErrs) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tt.wantErrs {
				assert.ErrorContains(t, err, want.Error())
			}
		})
	}
}

func TestLoadAndValidateMonitoringFrequency(t *testing.T) {
	for _, tc := range []struct {
		name, frequency string
		valid           bool
	}{
		{name: "positive", frequency: "1500ms", valid: true},
		{name: "missing"},
		{name: "invalid", frequency: "soon"},
		{name: "zero", frequency: "0s"},
		{name: "negative", frequency: "-5s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := types.DashboardConfig{Components: []*types.Component{{
				Name:   "Build Farm",
				Owners: []types.Owner{{User: "developer"}},
				Subcomponents: []types.SubComponent{{
					Name:       "Build 01",
					Monitoring: &types.Monitoring{ComponentMonitor: "build-monitor", Frequency: tc.frequency},
				}},
			}}}
			data, err := yaml.Marshal(&config)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(path, data, 0o600))

			_, err = loadAndValidateConfig(logrus.New(), path)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "monitoring.frequency for Build Farm/Build 01 must be a positive duration")
			}
		})
	}
}

func TestValidateOnlyOptionsValidation(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("components: []\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	opts := &Options{
		ConfigPath:   configPath,
		ValidateOnly: true,
	}
	if err := opts.Validate(); err != nil {
		t.Errorf("expected ValidateOnly to skip runtime checks, got error: %v", err)
	}

	opts = &Options{
		ValidateOnly: true,
	}
	if err := opts.Validate(); err == nil {
		t.Error("expected error when ConfigPath is empty even in ValidateOnly mode")
	}
}
