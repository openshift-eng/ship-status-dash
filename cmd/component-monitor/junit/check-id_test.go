package junit

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"ship-status-dash/pkg/types"
)

// historyJUnitResponses serves a finished job whose builds are listed newest first.
func historyJUnitResponses(bucket, job string, xmlByBuild [][2]string) map[string]mockHTTPResponse {
	ids := make([]string, 0, len(xmlByBuild))
	for _, b := range xmlByBuild {
		ids = append(ids, b[0])
	}
	responses := map[string]mockHTTPResponse{
		gcsProwObjectURL(bucket, job, prowObjectLatestBuild): {body: ids[0]},
		gcsListObjectURLTest(bucket, job):                    {body: gcsListBody(job, ids)},
	}
	for _, b := range xmlByBuild {
		responses[gcsProwObjectURL(bucket, job, b[0], prowObjectFinished)] = mockHTTPResponse{body: `{"timestamp":1,"result":"SUCCESS","passed":true}`}
		responses[gcsProwObjectURL(bucket, job, b[0], "artifacts", "junit_canary.xml")] = mockHTTPResponse{body: b[1]}
	}
	return responses
}

func mergeResponses(parts ...map[string]mockHTTPResponse) map[string]mockHTTPResponse {
	out := map[string]mockHTTPResponse{}
	for _, part := range parts {
		for k, v := range part {
			out[k] = v
		}
	}
	return out
}

func TestJUnitProber_CheckID(t *testing.T) {
	const (
		job51   = "periodic-ci-openshift-hypershift-release-5.1-periodics-e2e-aws"
		job52   = "periodic-ci-openshift-hypershift-release-5.2-periodics-e2e-aws"
		checkID = "create-hostedcluster"
	)
	bucket := defaultGCSBucket
	okXML := readJUnitFixture(t, "ok_single.xml")
	failingXML := readJUnitFixture(t, "failing.xml")
	zeroXML := readJUnitFixture(t, "zero_tests.xml")
	single := JUnitProberSettings{HistoryRuns: 1, ArtifactURLStyle: types.JUnitArtifactStyleGCS}
	history := JUnitProberSettings{HistoryRuns: 3, FailedRunsThreshold: 2, ArtifactURLStyle: types.JUnitArtifactStyleGCS}
	link := func(job, build string) types.ReportedLink {
		return types.ReportedLink{URL: prowSpyglassViewURL(bucket, job, build), LinkType: types.LinkTypeOther}
	}

	tests := []struct {
		name       string
		jobs       []string
		checkID    string
		settings   JUnitProberSettings
		maxAge     time.Duration
		responses  map[string]mockHTTPResponse
		wantError  bool
		wantStatus types.Status
		wantChecks []string
		// wantResults are substrings expected in the single reason, in order.
		wantResults []string
		absent      []string
		wantLinks   []types.ReportedLink
	}{
		{
			name:       "without a check id each job keeps its own reason and no links",
			jobs:       []string{job51, job52},
			settings:   single,
			responses:  mergeResponses(finishedJUnitResponses(bucket, job51, "11", failingXML), finishedJUnitResponses(bucket, job52, "22", failingXML)),
			wantStatus: types.StatusDegraded,
			wantChecks: []string{job51, job52},
		},
		{
			name:       "two failing jobs report one reason with evidence from each",
			jobs:       []string{job52, job51},
			checkID:    checkID,
			settings:   single,
			responses:  mergeResponses(finishedJUnitResponses(bucket, job51, "11", failingXML), finishedJUnitResponses(bucket, job52, "22", failingXML)),
			wantStatus: types.StatusDegraded,
			wantChecks: []string{checkID},
			wantResults: []string{
				job51 + ": build 11: 2/4 tests failed: git-clone, quay-pull; " + prowSpyglassViewURL(bucket, job51, "11"),
				job52 + ": build 22: 2/4 tests failed: git-clone, quay-pull; " + prowSpyglassViewURL(bucket, job52, "22"),
			},
			wantLinks: []types.ReportedLink{link(job51, "11"), link(job52, "22")},
		},
		{
			name:        "a passing job neither masks nor clears the failing job",
			jobs:        []string{job51, job52},
			checkID:     checkID,
			settings:    single,
			responses:   mergeResponses(finishedJUnitResponses(bucket, job51, "11", okXML), finishedJUnitResponses(bucket, job52, "22", failingXML)),
			wantStatus:  types.StatusDegraded,
			wantChecks:  []string{checkID},
			wantResults: []string{job52 + ": build 22: 2/4 tests failed"},
			absent:      []string{job51},
			wantLinks:   []types.ReportedLink{link(job52, "22")},
		},
		{
			name:       "all jobs passing is healthy",
			jobs:       []string{job51, job52},
			checkID:    checkID,
			settings:   single,
			responses:  mergeResponses(finishedJUnitResponses(bucket, job51, "11", okXML), finishedJUnitResponses(bucket, job52, "22", okXML)),
			wantStatus: types.StatusHealthy,
		},
		{
			name:        "single job uses the check id",
			jobs:        []string{job51},
			checkID:     checkID,
			settings:    single,
			responses:   finishedJUnitResponses(bucket, job51, "11", zeroXML),
			wantStatus:  types.StatusDegraded,
			wantChecks:  []string{checkID},
			wantResults: []string{job51 + ": build 11: zero tests found"},
			wantLinks:   []types.ReportedLink{link(job51, "11")},
		},
		{
			name:     "each job keeps its own threshold",
			jobs:     []string{job51, job52},
			checkID:  checkID,
			settings: history,
			responses: mergeResponses(
				historyJUnitResponses(bucket, job51, [][2]string{{"13", okXML}, {"12", failingXML}, {"11", failingXML}}),
				historyJUnitResponses(bucket, job52, [][2]string{{"23", okXML}, {"22", okXML}, {"21", failingXML}}),
			),
			wantStatus:  types.StatusDegraded,
			wantChecks:  []string{checkID},
			wantResults: []string{job51 + ": junit: 2 of the last 3 run(s) share the same failure pattern"},
			absent:      []string{job52},
			wantLinks:   []types.ReportedLink{link(job51, "12")},
		},
		{
			name:     "failures below each job's threshold are not pooled across jobs",
			jobs:     []string{job51, job52},
			checkID:  checkID,
			settings: history,
			responses: mergeResponses(
				historyJUnitResponses(bucket, job51, [][2]string{{"13", okXML}, {"12", okXML}, {"11", failingXML}}),
				historyJUnitResponses(bucket, job52, [][2]string{{"23", okXML}, {"22", okXML}, {"21", failingXML}}),
			),
			wantStatus: types.StatusHealthy,
		},
		{
			name:     "a stale job reports under the check id",
			jobs:     []string{job51, job52},
			checkID:  checkID,
			settings: JUnitProberSettings{HistoryRuns: 1, ArtifactURLStyle: types.JUnitArtifactStyleGCS, AlertOnNoRecentRun: true},
			maxAge:   time.Hour,
			responses: func() map[string]mockHTTPResponse {
				r := mergeResponses(finishedJUnitResponses(bucket, job51, "11", okXML), finishedJUnitResponses(bucket, job52, "22", okXML))
				r[gcsProwObjectURL(bucket, job51, "11", prowObjectStarted)] = mockHTTPResponse{body: staleStarted()}
				r[gcsListObjectURLTest(bucket, job51)] = mockHTTPResponse{body: gcsListBody(job51, []string{"11"})}
				r[gcsProwObjectURL(bucket, job52, "22", prowObjectStarted)] = mockHTTPResponse{body: recentStarted()}
				return r
			}(),
			wantStatus:  types.StatusDegraded,
			wantChecks:  []string{checkID},
			wantResults: []string{job51 + ": latest build 11 started"},
			absent:      []string{job52},
			wantLinks:   []types.ReportedLink{link(job51, "11")},
		},
		{
			name:      "an unreadable job still returns an error",
			jobs:      []string{job51, job52},
			checkID:   checkID,
			settings:  single,
			responses: finishedJUnitResponses(bucket, job52, "22", failingXML),
			wantError: true,
		},
		{
			// A passing sibling must not turn an unreadable job into a Healthy result.
			name:      "an unreadable job with a passing sibling is an error, not recovery",
			jobs:      []string{job51, job52},
			checkID:   checkID,
			settings:  single,
			responses: finishedJUnitResponses(bucket, job52, "22", okXML),
			wantError: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := tt.settings
			settings.CheckID = tt.checkID
			p := newJUnitProber(testComponentSlug, testSubComponentSlug, bucket, tt.jobs, tt.maxAge, types.SeverityDegraded, settings, &mockHTTPDoer{responses: tt.responses})
			res := probeJUnit(t, p)
			if tt.wantError {
				if res.Error == nil {
					t.Fatalf("expected error, got status=%s reasons=%#v", res.Status, res.Reasons)
				}
				if len(res.Reasons) != 0 {
					t.Fatalf("reasons = %#v, want none", res.Reasons)
				}
				return
			}
			if res.Error != nil {
				t.Fatalf("unexpected error: %v", res.Error)
			}
			if res.Status != tt.wantStatus {
				t.Fatalf("status = %s, want %s (reasons=%#v)", res.Status, tt.wantStatus, res.Reasons)
			}
			got := make([]string, len(res.Reasons))
			for i, reason := range res.Reasons {
				got[i] = reason.Check
				if reason.Type != types.CheckTypeJUnit {
					t.Fatalf("reason type = %s", reason.Type)
				}
			}
			if diff := cmp.Diff(tt.wantChecks, got, cmp.Transformer("nilEmpty", func(s []string) []string {
				if len(s) == 0 {
					return nil
				}
				return s
			})); diff != "" {
				t.Fatalf("checks (-want +got):\n%s", diff)
			}
			if tt.checkID == "" {
				for _, reason := range res.Reasons {
					if len(reason.Links) != 0 {
						t.Fatalf("links = %#v, want none without a check id", reason.Links)
					}
				}
				return
			}
			if len(res.Reasons) == 0 {
				return
			}
			results := res.Reasons[0].Results
			pos := 0
			for _, want := range tt.wantResults {
				idx := strings.Index(results[pos:], want)
				if idx < 0 {
					t.Fatalf("results %q missing %q (in order)", results, want)
				}
				pos += idx + len(want)
			}
			for _, absent := range tt.absent {
				if strings.Contains(results, absent) {
					t.Fatalf("results %q unexpectedly contain %q", results, absent)
				}
			}
			if diff := cmp.Diff(tt.wantLinks, res.Reasons[0].Links); diff != "" {
				t.Fatalf("links (-want +got):\n%s", diff)
			}
		})
	}
}
