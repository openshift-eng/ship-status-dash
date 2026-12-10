package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMergeReasonsByIdentity(t *testing.T) {
	junit := func(check, results string, urls ...string) Reason {
		r := Reason{Type: CheckTypeJUnit, Check: check, Results: results}
		for _, u := range urls {
			r.Links = append(r.Links, ReportedLink{URL: u, LinkType: LinkTypeOther})
		}
		return r
	}
	prom := Reason{Type: CheckTypePrometheus, Check: "create-hostedcluster", Results: "capacity low"}

	tests := []struct {
		name    string
		reasons []Reason
		want    []Reason
	}{
		{
			name:    "nil stays nil",
			reasons: nil,
			want:    nil,
		},
		{
			name:    "distinct identities are unchanged",
			reasons: []Reason{junit("job-a", "a failed"), junit("job-b", "b failed")},
			want:    []Reason{junit("job-a", "a failed"), junit("job-b", "b failed")},
		},
		{
			name: "same check merges results and links in sorted order",
			reasons: []Reason{
				junit("create-hostedcluster", "job-b: failed", "https://prow/b"),
				junit("create-hostedcluster", "job-a: failed", "https://prow/a"),
			},
			want: []Reason{
				junit("create-hostedcluster", "job-a: failed\n\njob-b: failed", "https://prow/a", "https://prow/b"),
			},
		},
		{
			name: "re-merging an already merged reason stays sorted",
			reasons: []Reason{
				junit("create-hostedcluster", "job-a: failed\n\njob-c: failed"),
				junit("create-hostedcluster", "job-b: failed"),
			},
			want: []Reason{
				junit("create-hostedcluster", "job-a: failed\n\njob-b: failed\n\njob-c: failed"),
			},
		},
		{
			name: "duplicate results and links are dropped",
			reasons: []Reason{
				junit("check", "job-a: failed", "https://prow/a"),
				junit("check", "job-a: failed", "https://prow/a"),
			},
			want: []Reason{junit("check", "job-a: failed", "https://prow/a")},
		},
		{
			name: "same check under another type stays separate",
			reasons: []Reason{
				junit("create-hostedcluster", "job-a: failed"),
				prom,
				junit("create-hostedcluster", "job-b: failed"),
			},
			want: []Reason{
				junit("create-hostedcluster", "job-a: failed\n\njob-b: failed"),
				prom,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, MergeReasonsByIdentity(tt.reasons))
		})
	}
}
