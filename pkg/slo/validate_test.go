package slo

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

func TestValidateDetails(t *testing.T) {
	ok := []byte(`{
		"payload_url": "https://example.test/release",
		"analysis_url": "https://example.test/analysis.html",
		"jobs": [{"name": "e2e", "url": "https://prow.example/job", "state": "failure", "notes": "flake", "recurring_count": 3}]
	}`)
	tests := []struct {
		name    string
		kind    string
		version int
		outcome string
		details []byte
		wantErr string
	}{
		{name: "v1", kind: payloadv1.Kind, version: payloadv1.SchemaVersion, details: ok},
		{name: "unknown field", kind: payloadv1.Kind, version: 1, details: []byte(`{"payload_url":"https://example.test","jobs":[],"extra":1}`), wantErr: "invalid payload_streams"},
		{name: "unknown version", kind: payloadv1.Kind, version: 2, details: ok, wantErr: "unknown workspace schema"},
		{name: "missing payload url", kind: payloadv1.Kind, version: 1, details: []byte(`{"jobs":[]}`), wantErr: "payload_url is required"},
		{
			name:    "shared causes and job references",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","shared_causes":[{"id":"1","text":"skew","url":"https://prow.example/run"}],"jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","note_ids":["1"],"notes":"7/7 children"}]}`),
		},
		{
			name:    "finished at",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","finished_at":"2026-10-06T16:00:00Z","jobs":[]}`),
		},
		{
			name:    "finished at not a timestamp",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","finished_at":"yesterday","jobs":[]}`),
			wantErr: "finished_at must be RFC3339",
		},
		{
			name:    "cause links",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","shared_causes":[{"id":"TRT-1","text":"OVN disruption","links":[{"label":"Jira","url":"https://issues.redhat.com/browse/TRT-1"},{"label":"incident","url":"https://example.test/incident"}]}],"jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","note_ids":["TRT-1"]}]}`),
		},
		{
			name:    "blank cause link",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","shared_causes":[{"id":"1","text":"skew","links":[{"label":"","url":"https://example.test"}]}],"jobs":[]}`),
			wantErr: "links[0].label is required",
		},
		{
			name:    "later pass on a job",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","later_pass":{"tag":"5.1.0-0.nightly-2026-10-06-120000","url":"https://prow.example/pass"}}]}`),
		},
		{
			name:    "later pass missing url",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","later_pass":{"tag":"later"}}]}`),
			wantErr: "later_pass.url is required",
		},
		{
			name:    "cause id with surrounding whitespace",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","shared_causes":[{"id":" 1","text":"skew"}],"jobs":[]}`),
			wantErr: "must not have surrounding whitespace",
		},
		{
			name:    "note id with surrounding whitespace",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","shared_causes":[{"id":"1","text":"skew"}],"jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","note_ids":["1 "]}]}`),
			wantErr: "note_ids[0] must not have surrounding whitespace",
		},
		{
			name:    "qualifiers",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"driver-toolkit","name":"dtk","state":"Failed","url":"https://example.test/qualifier/driver-toolkit"},{"id":"fips","name":"fips","state":"Passed","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
		},
		{
			name:    "qualifier missing name",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","state":"Passed","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
			wantErr: "qualifiers[0].name is required",
		},
		{
			name:    "qualifier state",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","name":"fips","state":"Success","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
			wantErr: "qualifiers[0].state is invalid",
		},
		{
			name:    "duplicate qualifier",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","name":"fips","state":"Passed","url":"https://example.test/a"},{"id":"fips","name":"fips","state":"Failed","url":"https://example.test/b"}],"jobs":[]}`),
			wantErr: `qualifiers[1].id "fips" is duplicated`,
		},
		{
			name:    "blank qualifier id",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"","name":"fips","state":"Passed","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
			wantErr: "qualifiers[0].id is required",
		},
		{
			name:    "qualifier id whitespace",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":" fips","name":"fips","state":"Passed","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
			wantErr: "qualifiers[0].id must not have surrounding whitespace",
		},
		{
			name:    "qualifier name whitespace",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","name":" fips","state":"Passed","url":"https://example.test/qualifier/fips"}],"jobs":[]}`),
			wantErr: "qualifiers[0].name must not have surrounding whitespace",
		},
		{
			name:    "blank qualifier url",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","name":"fips","state":"Passed","url":""}],"jobs":[]}`),
			wantErr: "qualifiers[0].url is required",
		},
		{
			name:    "javascript qualifier url",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","qualifiers":[{"id":"fips","name":"fips","state":"Passed","url":"javascript:alert(1)"}],"jobs":[]}`),
			wantErr: "qualifiers[0].url must be an absolute http or https URL",
		},
		{
			name:    "unknown note id",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","jobs":[{"name":"e2e","url":"https://prow.example/job","state":"failure","note_ids":["missing"]}]}`),
			wantErr: "does not match a shared cause",
		},
		{
			name:    "rejected awaiting analysis",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":"Pending","jobs":[]}`),
		},
		{
			name:    "pending verdict without analysis status",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","jobs":[]}`),
			wantErr: "controller_verdict on a Pending row requires analysis_status",
		},
		{
			name:    "analysis status without verdict",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","analysis_status":"Pending","jobs":[]}`),
			wantErr: "analysis_status requires controller_verdict",
		},
		{
			name:    "accepted verdict awaiting analysis",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Accepted","analysis_status":"Pending","jobs":[]}`),
			wantErr: "analysis_status requires controller_verdict Rejected",
		},
		{
			name:    "failed verdict awaiting analysis",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Failed","analysis_status":"Pending","jobs":[]}`),
			wantErr: "analysis_status requires controller_verdict Rejected",
		},
		{
			name:    "accepted verdict on pending row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Accepted","jobs":[]}`),
			wantErr: "controller_verdict on a Pending row must be Rejected",
		},
		{
			name:    "failed verdict on pending row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Failed","jobs":[]}`),
			wantErr: "controller_verdict on a Pending row must be Rejected",
		},
		{
			name:    "unknown verdict",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Ready","jobs":[]}`),
			wantErr: "controller_verdict must be Accepted, Rejected, or Failed",
		},
		{
			name:    "unknown analysis status",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":"Done","jobs":[]}`),
			wantErr: "analysis_status must be Pending",
		},
		{
			name:    "null verdict",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":null,"analysis_status":"Pending","jobs":[]}`),
			wantErr: "controller_verdict must be Accepted, Rejected, or Failed when present",
		},
		{
			name:    "empty verdict",
			kind:    payloadv1.Kind,
			version: 1,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"","jobs":[]}`),
			wantErr: "controller_verdict must be Accepted, Rejected, or Failed when present",
		},
		{
			name:    "null analysis status",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":null,"jobs":[]}`),
			wantErr: "analysis_status must be Pending when present",
		},
		{
			name:    "empty analysis status",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomePending,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":"","jobs":[]}`),
			wantErr: "analysis_status must be Pending when present",
		},
		{
			name:    "verdict kept on completed row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomeRejected,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","jobs":[]}`),
		},
		{
			name:    "accepted verdict on completed row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomeAccepted,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Accepted","jobs":[]}`),
		},
		{
			name:    "failed verdict on completed row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomeRejected,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Failed","jobs":[]}`),
		},
		{
			name:    "rejected verdict on force-accepted row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomeAccepted,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","jobs":[]}`),
		},
		{
			name:    "analysis status on completed row",
			kind:    payloadv1.Kind,
			version: 1,
			outcome: payloadv1.OutcomeRejected,
			details: []byte(`{"payload_url":"https://example.test","controller_verdict":"Rejected","analysis_status":"Pending","jobs":[]}`),
			wantErr: "analysis_status requires outcome Pending",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome := tt.outcome
			if outcome == "" {
				outcome = payloadv1.OutcomeRejected
			}
			err := ValidateDetails(tt.kind, tt.version, outcome, tt.details)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestValidateSettings(t *testing.T) {
	valid := func(mutate func(*payloadv1.Settings)) *types.SLOWorkspace {
		settings := payloadv1.Settings{
			Window: "48h", MinAccepted: 3, RecentPayloads: 4,
			Streams: []payloadv1.Stream{{ReleaseController: "amd64", Name: "5.1.0-0.nightly"}},
		}
		if mutate != nil {
			mutate(&settings)
		}
		raw, err := json.Marshal(settings)
		require.NoError(t, err)
		return &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: payloadv1.SchemaVersion, Spec: raw}
	}

	tests := []struct {
		name    string
		ws      *types.SLOWorkspace
		wantErr string
	}{
		{name: "non-default configuration", ws: valid(nil)},
		{name: "empty spec", ws: &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: 1}, wantErr: "workspace settings are required"},
		{
			name:    "unknown field",
			ws:      &types.SLOWorkspace{Kind: payloadv1.Kind, SchemaVersion: 1, Spec: []byte(`{"window":"24h","min_accepted":1,"recent_payloads":1,"streams":[{"release_controller":"amd64","name":"n"}],"extra":true}`)},
			wantErr: "invalid payload_streams",
		},
		{name: "invalid window", ws: valid(func(s *payloadv1.Settings) { s.Window = "nope" }), wantErr: "window must be a positive duration"},
		{name: "nonpositive window", ws: valid(func(s *payloadv1.Settings) { s.Window = "0s" }), wantErr: "window must be a positive duration"},
		{name: "negative window", ws: valid(func(s *payloadv1.Settings) { s.Window = "-1h" }), wantErr: "window must be a positive duration"},
		{name: "nonpositive min_accepted", ws: valid(func(s *payloadv1.Settings) { s.MinAccepted = 0 }), wantErr: "min_accepted must be positive"},
		{name: "nonpositive recent_payloads", ws: valid(func(s *payloadv1.Settings) { s.RecentPayloads = 0 }), wantErr: "recent_payloads must be positive"},
		{name: "missing streams", ws: valid(func(s *payloadv1.Settings) { s.Streams = nil }), wantErr: "streams is required"},
		{name: "blank stream name", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: " "}}
		}), wantErr: "stream name is required"},
		{name: "duplicate stream", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{
				{ReleaseController: "amd64", Name: "nightly"},
				{ReleaseController: "arm64", Name: "nightly"},
			}
		}), wantErr: `duplicate stream "nightly"`},
		{name: "missing release controller", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{Name: "nightly"}}
		}), wantErr: "release_controller is required"},
		{name: "per-stream window", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", Window: "168h"}}
		})},
		{name: "per-stream min_accepted", ws: valid(func(s *payloadv1.Settings) {
			min := 2
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", MinAccepted: &min}}
		})},
		{name: "invalid per-stream window", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", Window: "bad"}}
		}), wantErr: "stream \"nightly\": window must be a positive duration"},
		{name: "nonpositive per-stream window", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", Window: "0s"}}
		}), wantErr: "stream \"nightly\": window must be a positive duration"},
		{name: "nonpositive per-stream min_accepted", ws: valid(func(s *payloadv1.Settings) {
			min := 0
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", MinAccepted: &min}}
		}), wantErr: "stream \"nightly\": min_accepted must be positive"},
		{name: "valid release_controller_url", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", ReleaseControllerURL: "https://example.com/controller"}}
		})},
		{name: "javascript release_controller_url", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", ReleaseControllerURL: "javascript:alert(1)"}}
		}), wantErr: "stream \"nightly\": release_controller_url must be an absolute http or https URL"},
		{name: "relative release_controller_url", ws: valid(func(s *payloadv1.Settings) {
			s.Streams = []payloadv1.Stream{{ReleaseController: "amd64", Name: "nightly", ReleaseControllerURL: "/relative/path"}}
		}), wantErr: "stream \"nightly\": release_controller_url must be an absolute http or https URL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSettings(tt.ws)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
