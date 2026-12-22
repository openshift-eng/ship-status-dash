package types

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestValidateTeamSLOs(t *testing.T) {
	incident := func(flag bool) *Component {
		return &Component{
			Name: "TRT Incidents", Slug: "trt-incidents", ShipTeam: "Other", SLOComponent: flag,
			Subcomponents: []SubComponent{{Name: "Incidents", Slug: "incidents"}},
		}
	}
	team := func(slugs ...string) TeamSLOConfig {
		return TeamSLOConfig{
			Team:          "TRT",
			Owners:        []Owner{{User: "chai-bot"}},
			SLOComponents: slugs,
			SLOs:          []NamedSLO{{Name: "accepted-payload-per-day", Source: "payload_acceptance"}},
		}
	}
	withWorkspace := func(slos ...NamedSLO) *DashboardConfig {
		return &DashboardConfig{TeamSLOs: []TeamSLOConfig{{
			Team:   "TRT",
			Owners: []Owner{{User: "chai-bot"}},
			SLOs:   slos,
		}}}
	}
	ws := func() *SLOWorkspace {
		return &SLOWorkspace{Kind: "payload_streams", SchemaVersion: 1}
	}
	known := func(kind string, version int) bool {
		return kind == "payload_streams" && version == 1
	}

	second := team("trt-incidents")
	second.Team = "Widget"

	tests := []struct {
		name     string
		cfg      *DashboardConfig
		known    func(string, int) bool
		wantErrs []error
	}{
		{
			name: "one workspace",
			cfg: withWorkspace(NamedSLO{
				Name: "accepted-payload-per-day", Source: "payload_acceptance", Workspace: ws(),
			}),
			known: known,
		},
		{
			name: "two workspaces",
			cfg: withWorkspace(
				NamedSLO{Name: "a", Source: "payload_acceptance", Workspace: ws()},
				NamedSLO{Name: "b", Source: "payload_acceptance", Workspace: ws()},
			),
			known:    known,
			wantErrs: []error{errors.New("only one workspace is allowed")},
		},
		{
			name:     "missing owners",
			cfg:      &DashboardConfig{TeamSLOs: []TeamSLOConfig{{Team: "TRT", SLOs: []NamedSLO{{Name: "a", Source: "payload_acceptance"}}}}},
			wantErrs: []error{errors.New("owners is required")},
		},
		{
			name: "unknown schema",
			cfg: withWorkspace(NamedSLO{
				Name: "a", Source: "payload_acceptance",
				Workspace: &SLOWorkspace{Kind: "payload_streams", SchemaVersion: 9},
			}),
			known:    known,
			wantErrs: []error{errors.New("unknown workspace schema")},
		},
		{
			name: "listed flagged component",
			cfg:  &DashboardConfig{Components: []*Component{incident(true)}, TeamSLOs: []TeamSLOConfig{team("trt-incidents")}},
		},
		{
			name:     "missing component",
			cfg:      &DashboardConfig{TeamSLOs: []TeamSLOConfig{team("trt-incidents")}},
			wantErrs: []error{errors.New(`slo_component "trt-incidents" does not exist`)},
		},
		{
			name:     "not marked",
			cfg:      &DashboardConfig{Components: []*Component{incident(false)}, TeamSLOs: []TeamSLOConfig{team("trt-incidents")}},
			wantErrs: []error{errors.New(`component "trt-incidents" is not marked slo_component`)},
		},
		{
			name:     "flagged but not listed",
			cfg:      &DashboardConfig{Components: []*Component{incident(true)}, TeamSLOs: []TeamSLOConfig{team()}},
			wantErrs: []error{errors.New(`component "trt-incidents" is marked slo_component but is not listed`)},
		},
		{
			name:     "duplicate on one team",
			cfg:      &DashboardConfig{Components: []*Component{incident(true)}, TeamSLOs: []TeamSLOConfig{team("trt-incidents", "trt-incidents")}},
			wantErrs: []error{errors.New(`duplicate slo_component "trt-incidents"`)},
		},
		{
			name:     "listed on two teams",
			cfg:      &DashboardConfig{Components: []*Component{incident(true)}, TeamSLOs: []TeamSLOConfig{team("trt-incidents"), second}},
			wantErrs: []error{errors.New(`listed on both "TRT" and "Widget"`)},
		},
		{
			name: "reports all errors",
			cfg: &DashboardConfig{
				TeamSLOs: []TeamSLOConfig{
					{
						Team: "Alpha",
					},
					{
						Team:          "Beta",
						Owners:        []Owner{{User: "user"}},
						SLOComponents: []string{"missing-slug"},
						SLOs: []NamedSLO{
							{Name: "slo-a", Source: ""},
						},
					},
				},
			},
			wantErrs: []error{
				errors.New(`"Alpha": owners is required`),
				errors.New(`"missing-slug" does not exist`),
				errors.New("source is required"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.ValidateTeamSLOs(tt.known, nil)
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

func TestValidateTeamSLOsSpecCallback(t *testing.T) {
	cfg := &DashboardConfig{TeamSLOs: []TeamSLOConfig{{
		Team:   "TRT",
		Owners: []Owner{{User: "chai-bot"}},
		SLOs: []NamedSLO{{
			Name:      "accepted-payload-per-day",
			Source:    "payload_acceptance",
			Workspace: &SLOWorkspace{Kind: "payload_streams", SchemaVersion: 1},
		}},
	}}}
	err := cfg.ValidateTeamSLOs(func(kind string, version int) bool {
		return kind == "payload_streams" && version == 1
	}, func(*SLOWorkspace) error {
		return errors.New("window must be a positive duration")
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `team_slos "TRT"`)
	assert.Contains(t, err.Error(), "window must be a positive duration")
}

func TestCheckedInDashboardConfigsListSLOComponents(t *testing.T) {
	known := func(kind string, version int) bool {
		return kind == "payload_streams" && version == 1
	}
	for path, teams := range map[string]map[string][]string{
		"../../hack/local/dashboard/config.yaml": {
			"TRT":           {"trt-incidents"},
			"Patch Manager": {},
		},
		"../../test/e2e/scripts/dashboard-config.yaml": {"TRT": {"trt-incidents"}},
	} {
		t.Run(path, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			var cfg DashboardConfig
			require.NoError(t, yaml.Unmarshal(raw, &cfg))
			cfg.AssignSlugs()
			require.NoError(t, cfg.ValidateTeamSLOs(known, nil))
			require.Len(t, cfg.TeamSLOs, len(teams))

			encoded, err := yaml.Marshal(&cfg)
			require.NoError(t, err)
			var again DashboardConfig
			require.NoError(t, yaml.Unmarshal(encoded, &again))
			again.AssignSlugs()
			require.NoError(t, again.ValidateTeamSLOs(known, nil))
			for name, components := range teams {
				team, reloaded := cfg.TeamSLOByTeam(name), again.TeamSLOByTeam(name)
				require.NotNil(t, team, name)
				require.NotNil(t, reloaded, name)
				assert.ElementsMatch(t, components, team.SLOComponents, name)
				assert.ElementsMatch(t, components, reloaded.SLOComponents, name)
				require.NotNil(t, team.Workspace(), name)
				require.NotNil(t, reloaded.Workspace(), name)
				assert.NotEmpty(t, team.Workspace().Spec, name)
				assert.JSONEq(t, string(team.Workspace().Spec), string(reloaded.Workspace().Spec), name)
			}
		})
	}
}

func TestSLOComponentsForTeam(t *testing.T) {
	cfg := &DashboardConfig{
		Components: []*Component{
			{
				Name: "TRT Incidents", Slug: "trt-incidents", ShipTeam: "Other", SLOComponent: true,
				Subcomponents: []SubComponent{{Name: "Incidents", Slug: "incidents"}},
			},
			{
				Name: "Also Flagged", Slug: "also-flagged", ShipTeam: "TRT", SLOComponent: true,
				Subcomponents: []SubComponent{{Name: "Other", Slug: "other"}},
			},
		},
		TeamSLOs: []TeamSLOConfig{{
			Team:          "TRT",
			SLOComponents: []string{"trt-incidents"},
		}},
	}
	outages := map[SubComponentRef][]Outage{
		{ComponentSlug: "trt-incidents", SubSlug: "incidents"}: {{Description: "open"}},
		{ComponentSlug: "also-flagged", SubSlug: "other"}:      {{Description: "ignored"}},
	}

	tests := []struct {
		team      string
		wantComp  string
		wantSub   string
		wantCount int
	}{
		{team: "TRT", wantComp: "TRT Incidents", wantSub: "Incidents", wantCount: 1},
		{team: "Other", wantCount: 0},
	}
	for _, tt := range tests {
		t.Run(tt.team, func(t *testing.T) {
			got := cfg.SLOComponentsForTeam(tt.team, outages)
			require.Len(t, got, tt.wantCount)
			if tt.wantCount == 0 {
				return
			}
			assert.Equal(t, tt.wantComp, got[0].Component)
			assert.Equal(t, tt.wantSub, got[0].SubComponent)
			require.Len(t, got[0].Outages, 1)
			assert.Equal(t, "open", got[0].Outages[0].Description)
		})
	}
}

func TestSummaryTeamNames(t *testing.T) {
	cfg := &DashboardConfig{
		Components: []*Component{{Name: "Incidents", ShipTeam: "Lonely", SLOComponent: true}},
		TeamSLOs:   []TeamSLOConfig{{Team: "TRT"}, {Team: "TRT"}, {Team: ""}},
	}
	assert.Equal(t, []string{"TRT"}, cfg.SummaryTeamNames())
}
