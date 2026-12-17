package types

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestNewReasons(t *testing.T) {
	http := Reason{Type: CheckTypeHTTP, Check: "health", Results: "timeout"}
	changed := Reason{Type: CheckTypeHTTP, Check: "health", Results: "unavailable"}
	readiness := Reason{Type: CheckTypeHTTP, Check: "readiness"}
	prometheus := Reason{Type: CheckTypePrometheus, Check: "health"}

	tests := []struct {
		name     string
		existing []Reason
		incoming []Reason
		want     []Reason
	}{
		{
			name:     "keep only first occurrences from an initial report",
			incoming: []Reason{http, changed, prometheus, http},
			want:     []Reason{http, prometheus},
		},
		{
			name:     "distinct types and checks are new regardless of result text",
			existing: []Reason{http},
			incoming: []Reason{changed, readiness, prometheus, readiness},
			want:     []Reason{readiness, prometheus},
		},
		{
			name:     "ignore repeated identities",
			existing: []Reason{http, prometheus},
			incoming: []Reason{changed, prometheus},
		},
		{
			name:     "no reasons in report",
			existing: []Reason{http},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, NewReasons(tt.existing, tt.incoming)); diff != "" {
				t.Errorf("NewReasons() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
