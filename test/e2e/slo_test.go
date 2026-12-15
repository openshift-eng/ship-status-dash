package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/wait"

	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/slo/seed"
	"ship-status-dash/pkg/types"
)

type e2eItem struct {
	ID         uint                     `json:"id"`
	ItemKey    string                   `json:"item_key"`
	GroupKey   string                   `json:"group_key"`
	OccurredAt time.Time                `json:"occurred_at"`
	Outcome    string                   `json:"outcome"`
	Details    json.RawMessage          `json:"details"`
	Notes      string                   `json:"notes"`
	UpdatedBy  string                   `json:"updated_by"`
	Links      []types.SLOWorkspaceLink `json:"links"`
}

type e2eStream struct {
	Key                  string     `json:"key"`
	ReleaseController    string     `json:"release_controller"`
	ReleaseControllerURL string     `json:"release_controller_url,omitempty"`
	Accepted             int        `json:"accepted"`
	Met                  bool       `json:"met"`
	LastAcceptedAt       *time.Time `json:"last_accepted_at,omitempty"`
}

type e2eResult struct {
	Window string `json:"window"`
	Target struct {
		MinAccepted int `json:"min_accepted"`
	} `json:"target"`
	Streams []e2eStream `json:"streams"`
}

type e2eEvaluation struct {
	Name        string          `json:"name"`
	DisplayName string          `json:"display_name"`
	Source      string          `json:"source"`
	Met         bool            `json:"met"`
	Result      json.RawMessage `json:"result"`
}

type e2eWorkspace struct {
	Kind          string          `json:"kind"`
	SchemaVersion int             `json:"schema_version"`
	Spec          json.RawMessage `json:"spec"`
}

type e2eComponent struct {
	Component    string         `json:"component"`
	SubComponent string         `json:"sub_component"`
	Outages      []types.Outage `json:"outages"`
}

type e2eTeamView struct {
	Team          string          `json:"team"`
	Workspace     *e2eWorkspace   `json:"workspace"`
	Evaluations   []e2eEvaluation `json:"evaluations"`
	SLOComponents []e2eComponent  `json:"slo_components"`
	Items         []e2eItem       `json:"items"`
}

type e2eSummary struct {
	Teams []struct {
		Team          string          `json:"team"`
		Evaluations   []e2eEvaluation `json:"evaluations"`
		SLOComponents []e2eComponent  `json:"slo_components"`
	} `json:"teams"`
}

const (
	sloTeam          = "TRT"
	trtPayloadKind   = "payload_streams"
	trtStreamNightly = "5.1.0-0.nightly"
	trtStreamCI      = "5.1.0-0.ci"
	sloItemsPath     = "/api/teams/" + sloTeam + "/slo/items"
)

func TestE2E_TeamSLO(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping e2e test in short mode")
	}

	serverURL := os.Getenv("TEST_SERVER_URL")
	mockOauthProxyURL := os.Getenv("TEST_MOCK_OAUTH_PROXY_URL")
	require.NotEmpty(t, serverURL)
	require.NotEmpty(t, mockOauthProxyURL)

	client, err := NewTestHTTPClient(serverURL, mockOauthProxyURL)
	require.NoError(t, err)

	t.Cleanup(func() { deleteWorkspaceItems(t, client) })

	t.Run("PublicRead", testSLOPublicRead(client))
	t.Run("PruneCandidate", testSeededPruneCandidate(client))
	t.Run("ListAPIsOmitSLOComponent", testSLOListAPIsOmitComponent(client))
	t.Run("Authorization", testSLOAuthorization(client))
	t.Run("DeveloperUpsert", testSLODeveloperUpsert(client))
	t.Run("SLOComponentOutage", testSLOComponentOutage(client))
	t.Run("MissDoesNotCreateOutage", testSLOMissDoesNotCreateOutage(client))

	t.Run("TRTPayloadStreams", func(t *testing.T) {
		t.Run("Workspace", testTRTPayloadStreamsWorkspace(client))
		t.Run("RejectsIncompleteDetails", testTRTPayloadStreamsRejectsIncompleteDetails(client))
		t.Run("Qualifiers", testTRTPayloadQualifiers(client))
		t.Run("Upsert", testTRTPayloadStreamsUpsert(client))
		t.Run("PendingToAccepted", testTRTPayloadStreamsPendingToAccepted(client))
		t.Run("RejectedAwaitingAnalysis", testTRTPayloadStreamsRejectedAwaitingAnalysis(client))
		t.Run("Evaluation", testTRTPayloadStreamsEvaluation(client))
		t.Run("ReplaceAndLink", testTRTPayloadStreamsReplaceAndLink(client))
		t.Run("Prune", testTRTPayloadStreamsPrune(client))
	})
}

func testSeededPruneCandidate(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		view := getTeamSLO(t, client)
		require.NotNil(t, view.Workspace)
		settings := workspaceSettings(t, view.Workspace)
		require.NotEmpty(t, settings.Streams)
		stream := settings.Streams[0].Name

		created := putSLOItemChai(t, client, mustSLOItemBody(t, seed.PruneCandidateItemKey, stream, "Rejected", time.Now().UTC().Add(-seed.PruneCandidateAgo), "", payloadDetails(t, "https://example.com/prune-candidate", nil)))
		require.Equal(t, seed.PruneCandidateItemKey, created.ItemKey)
		require.NotZero(t, created.ID)
		// The row is already outside the retained set. A 15s prune tick can delete it
		// before the next GET, so the PUT response is the presence proof.
		waitForItem(t, client, seed.PruneCandidateItemKey, false)
	}
}

func testSLOPublicRead(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		view := getTeamSLO(t, client)
		assertSeededWorkspace(t, view)

		summary := getSLOSummary(t, client)
		require.Len(t, summary.Teams, 1)
		assert.Equal(t, sloTeam, summary.Teams[0].Team)
		assertEvaluationsMatch(t, view.Evaluations, summary.Teams[0].Evaluations)
		assert.NotContains(t, summaryTeamKeys(t, client), "items")
		require.NotNil(t, seedOutageIn(summary.Teams[0].SLOComponents))

		unknown := getTeamSLOPath(t, client, "/api/teams/Nope/slo")
		assert.Equal(t, "Nope", unknown.Team)
		assert.Nil(t, unknown.Workspace)
		assert.Empty(t, unknown.Evaluations)
		assert.Empty(t, unknown.Items)
	}
}

func testSLOListAPIsOmitComponent(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		for _, component := range getComponents(t, client) {
			assert.NotEqual(t, trtIncidentsComponent, component.Name)
		}
		for _, sub := range getSubComponents(t, client, "", "", "TRT") {
			assert.NotEqual(t, trtIncidentsComponent, sub.ComponentName)
		}

		component := getComponent(t, client, trtIncidentsComponent)
		assert.Equal(t, trtIncidentsComponent, component.Name)
		assert.True(t, component.SLOComponent)
		require.Len(t, component.Subcomponents, 1)
		assert.Equal(t, trtIncidentsSub, component.Subcomponents[0].Name)
	}
}

func testSLOAuthorization(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		body := mustSLOItemBody(t, "e2e-unauth", trtStreamNightly, "Rejected", time.Now().UTC(), "nope", payloadDetails(t, "https://example.com/p", nil))

		t.Run("chai-bot without acting_for returns 400", func(t *testing.T) {
			resp, err := client.PutWithBearerToken(sloItemsPath, body, chaiBotSAToken)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		})

		t.Run("chai-bot acting for an unauthorized user returns 403", func(t *testing.T) {
			resp, err := client.PutWithBearerToken(sloItemsPath, body, chaiBotSAToken, "stranger")
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})

		t.Run("editor is not a team SLO owner", func(t *testing.T) {
			editor, err := NewTestHTTPClientWithUsername(client.publicURL, client.protectedURL, "editor")
			require.NoError(t, err)
			resp, err := editor.Put(sloItemsPath, body)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})

		t.Run("editor is forbidden on every SLO mutation", func(t *testing.T) {
			keptCount := 2
			created := putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-auth-keep", trtStreamNightly, "Rejected", time.Now().UTC().Add(-time.Hour), "kept", payloadDetails(t, "https://example.com/keep", &keptCount)))
			t.Cleanup(func() { deleteSLOItem(t, client, created.ItemKey) })
			link := putSLOLinkChai(t, client, created.ItemKey, map[string]string{
				"url":       "https://redhat.atlassian.net/browse/TRT-KEEP",
				"link_type": "jira",
			})
			editor, err := NewTestHTTPClientWithUsername(client.publicURL, client.protectedURL, "editor")
			require.NoError(t, err)
			forbid := func(resp *http.Response, err error) {
				t.Helper()
				require.NoError(t, err)
				defer resp.Body.Close()
				assert.Equal(t, http.StatusForbidden, resp.StatusCode)
			}

			forbid(editor.Put(sloItemsPath, mustSLOItemBody(t, created.ItemKey, trtStreamNightly, "Accepted", time.Now().UTC(), "changed", payloadDetails(t, "https://example.com/changed", nil))))
			forbid(editor.Delete(sloItemPath(created.ItemKey)))
			linkBody, err := json.Marshal(map[string]string{"url": "https://example.com/editor", "link_type": "other"})
			require.NoError(t, err)
			forbid(editor.Put(sloItemPath(created.ItemKey)+"/links", linkBody))
			forbid(editor.Delete(sloItemLinkPath(created.ItemKey, link.ID)))

			stored := itemByKey(t, getTeamSLO(t, client).Items, created.ItemKey)
			require.NotNil(t, stored)
			assert.Equal(t, created.ID, stored.ID)
			assert.Equal(t, "Rejected", stored.Outcome)
			assert.Equal(t, "kept", stored.Notes)
			require.Len(t, stored.Links, 1)
			assert.Equal(t, link.ID, stored.Links[0].ID)
			assert.Equal(t, link.URL, stored.Links[0].URL)
		})

		t.Run("unknown schema is rejected", func(t *testing.T) {
			bad := mustSLOItemBody(t, "e2e-bad-schema", trtStreamNightly, "Accepted", time.Now().UTC(), "", payloadDetails(t, "https://example.com/p", nil))
			var payload map[string]interface{}
			require.NoError(t, json.Unmarshal(bad, &payload))
			payload["schema_version"] = 99
			encoded, err := json.Marshal(payload)
			require.NoError(t, err)
			resp, err := client.PutWithBearerToken(sloItemsPath, encoded, chaiBotSAToken, "chai-bot")
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		})

		keys := itemKeys(getTeamSLO(t, client).Items)
		assert.NotContains(t, keys, "e2e-unauth")
		assert.NotContains(t, keys, "e2e-bad-schema")
		assert.NotEmpty(t, keys)
	}
}

func testTRTPayloadStreamsWorkspace(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)

		view := getTeamSLO(t, client)
		require.NotNil(t, view.Workspace)
		assert.Equal(t, trtPayloadKind, view.Workspace.Kind)
		assert.Equal(t, 1, view.Workspace.SchemaVersion)
		settings := workspaceSettings(t, view.Workspace)
		assert.Equal(t, 2, settings.RecentPayloads)
		assert.Equal(t, "24h", settings.Window)
		require.Len(t, view.Evaluations, 1)
		ev := view.Evaluations[0]
		result := payloadResult(t, ev)
		assert.Equal(t, "accepted-payload-per-day", ev.Name)
		assert.Equal(t, "24h", result.Window)
		assert.Equal(t, 1, result.Target.MinAccepted)
		assert.False(t, ev.Met)
		require.Len(t, result.Streams, 2)
		assert.Equal(t, trtStreamNightly, result.Streams[0].Key)
		assert.Equal(t, trtStreamCI, result.Streams[1].Key)
		assert.False(t, result.Streams[0].Met)
		assert.Nil(t, result.Streams[0].LastAcceptedAt)
	}
}

func testTRTPayloadStreamsRejectsIncompleteDetails(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		bad := mustSLOItemBody(t, "e2e-bad-details", trtStreamNightly, "Accepted", time.Now().UTC(), "", json.RawMessage(`{"payload_url":"https://example.com/p"}`))
		resp, err := client.PutWithBearerToken(sloItemsPath, bad, chaiBotSAToken, "chai-bot")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Empty(t, getTeamSLO(t, client).Items)
	}
}

func testTRTPayloadQualifiers(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC().Truncate(time.Microsecond)
		qualifiers := []payloadv1.PayloadQualifier{
			{ID: "driver-toolkit", Name: "dtk", State: payloadv1.QualifierFailed, URL: "https://example.com/qualifier/driver-toolkit"},
			{ID: "fips", Name: "fips", State: payloadv1.QualifierPassed, URL: "https://example.com/qualifier/fips"},
			{ID: "signoff", Name: "sign", State: payloadv1.QualifierAccepted, URL: "https://example.com/qualifier/signoff"},
		}
		created := putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-qualifiers", trtStreamNightly, "Rejected", now, "", payloadDetailsWithQualifiers(t, "https://example.com/q", qualifiers)))
		assert.Equal(t, qualifiers, payloadDoc(t, created.Details).Qualifiers)

		stored := itemByKey(t, getTeamSLO(t, client).Items, "e2e-qualifiers")
		require.NotNil(t, stored)
		assert.Equal(t, qualifiers, payloadDoc(t, stored.Details).Qualifiers)

		edited := append([]payloadv1.PayloadQualifier(nil), qualifiers...)
		edited[1].State = payloadv1.QualifierFailed
		replaced := putSLOItemDeveloper(t, client, mustSLOItemBody(t, "e2e-qualifiers", trtStreamNightly, "Rejected", now, "", payloadDetailsWithQualifiers(t, "https://example.com/q", edited)))
		assert.Equal(t, created.ID, replaced.ID)
		assert.Equal(t, "developer", replaced.UpdatedBy)
		assert.Equal(t, edited, payloadDoc(t, replaced.Details).Qualifiers)

		bad := payloadDetailsWithQualifiers(t, "https://example.com/q", []payloadv1.PayloadQualifier{{
			ID: "fips", Name: "fips", State: payloadv1.QualifierPassed, URL: "javascript:alert(1)",
		}})
		resp, err := client.PutWithBearerToken(sloItemsPath, mustSLOItemBody(t, "e2e-qualifiers", trtStreamNightly, "Rejected", now, "", bad), chaiBotSAToken, "chai-bot")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		stored = itemByKey(t, getTeamSLO(t, client).Items, "e2e-qualifiers")
		require.NotNil(t, stored)
		assert.Equal(t, edited, payloadDoc(t, stored.Details).Qualifiers)
	}
}

func testTRTPayloadStreamsUpsert(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC()
		countA := 2
		first := putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-a", trtStreamNightly, "Accepted", now.Add(-3*time.Hour), "first", payloadDetails(t, "https://example.com/a", &countA)))
		assert.Equal(t, "chai-bot", first.UpdatedBy)
		assert.Equal(t, 2, jobRecurringCount(t, first.Details))

		countB := 4
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-b", trtStreamNightly, "Rejected", now.Add(-2*time.Hour), "second", payloadDetails(t, "https://example.com/b", &countB)))
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-c", trtStreamNightly, "Rejected", now.Add(-time.Hour), "third", payloadDetails(t, "https://example.com/c", nil)))

		view := getTeamSLO(t, client)
		assert.ElementsMatch(t, []string{"e2e-a", "e2e-b", "e2e-c"}, itemKeys(view.Items))
		storedB := itemByKey(t, view.Items, "e2e-b")
		require.NotNil(t, storedB)
		assert.Equal(t, 4, jobRecurringCount(t, storedB.Details))
		assert.Equal(t, 2, jobRecurringCount(t, first.Details))
	}
}

func testTRTPayloadStreamsPendingToAccepted(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		const key = "e2e-pending-to-accepted"
		occurred := time.Now().UTC()
		details := json.RawMessage(`{"payload_url":"https://example.com/payload","jobs":[]}`)
		published := putSLOItemChai(t, client, mustSLOItemBody(t, key, trtStreamNightly, payloadv1.OutcomePending, occurred, "", details))
		view := getTeamSLO(t, client)
		require.Len(t, view.Items, 1)
		assert.Equal(t, key, view.Items[0].ItemKey)
		assert.Equal(t, published.ID, view.Items[0].ID)
		assert.Equal(t, payloadv1.OutcomePending, view.Items[0].Outcome)
		assert.Zero(t, streamByKey(t, view.Evaluations[0], trtStreamNightly).Accepted)

		putSLOItemChai(t, client, mustSLOItemBody(t, key, trtStreamNightly, payloadv1.OutcomeAccepted, occurred, "", details))
		view = getTeamSLO(t, client)
		require.Len(t, view.Items, 1)
		assert.Equal(t, key, view.Items[0].ItemKey)
		assert.Equal(t, published.ID, view.Items[0].ID)
		assert.Equal(t, payloadv1.OutcomeAccepted, view.Items[0].Outcome)
		assert.Equal(t, 1, streamByKey(t, view.Evaluations[0], trtStreamNightly).Accepted)
	}
}

func testTRTPayloadStreamsRejectedAwaitingAnalysis(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC()
		plain := json.RawMessage(`{"payload_url":"https://example.com/payload","jobs":[]}`)
		awaiting := json.RawMessage(`{"payload_url":"https://example.com/payload","controller_verdict":"Rejected","analysis_status":"Pending","jobs":[]}`)
		const newer, older string = "e2e-newer-in-flight", "e2e-older-awaiting"
		putSLOItemChai(t, client, mustSLOItemBody(t, newer, trtStreamNightly, payloadv1.OutcomePending, now.Add(-time.Hour), "", plain))
		published := putSLOItemChai(t, client, mustSLOItemBody(t, older, trtStreamNightly, payloadv1.OutcomePending, now.Add(-7*time.Hour), "", awaiting))
		doc := payloadDoc(t, published.Details)
		assert.Equal(t, payloadv1.OutcomeRejected, doc.ControllerVerdict)
		assert.Equal(t, payloadv1.AnalysisPending, doc.AnalysisStatus)

		resp, err := client.PutWithBearerToken(sloItemsPath, mustSLOItemBody(t, older, trtStreamNightly, payloadv1.OutcomeRejected, now.Add(-7*time.Hour), "", awaiting), chaiBotSAToken, "chai-bot")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

		// The newer nightly finishes first; the older row must remain stored and Pending.
		putSLOItemChai(t, client, mustSLOItemBody(t, newer, trtStreamNightly, payloadv1.OutcomeAccepted, now.Add(-time.Hour), "", plain))
		view := getTeamSLO(t, client)
		stored := itemByKey(t, view.Items, older)
		require.NotNil(t, stored)
		assert.Equal(t, published.ID, stored.ID)
		assert.Equal(t, payloadv1.OutcomePending, stored.Outcome)
		assert.Equal(t, 1, streamByKey(t, view.Evaluations[0], trtStreamNightly).Accepted)

		// Analysis finishes: the same key is replaced in place with the completed
		// outcome. The controller verdict may stay; analysis_status is dropped.
		completed := json.RawMessage(`{"payload_url":"https://example.com/payload","controller_verdict":"Rejected","jobs":[]}`)
		putSLOItemChai(t, client, mustSLOItemBody(t, older, trtStreamNightly, payloadv1.OutcomeRejected, now.Add(-7*time.Hour), "", completed))
		view = getTeamSLO(t, client)
		stored = itemByKey(t, view.Items, older)
		require.NotNil(t, stored)
		assert.Equal(t, published.ID, stored.ID)
		assert.Equal(t, payloadv1.OutcomeRejected, stored.Outcome)
		storedDoc := payloadDoc(t, stored.Details)
		assert.Equal(t, payloadv1.OutcomeRejected, storedDoc.ControllerVerdict)
		assert.Empty(t, storedDoc.AnalysisStatus)
		assert.Equal(t, 1, streamByKey(t, view.Evaluations[0], trtStreamNightly).Accepted)
	}
}

func testTRTPayloadStreamsEvaluation(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC()
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-nightly-accepted", trtStreamNightly, "Accepted", now.Add(-time.Hour), "", payloadDetails(t, "https://example.com/nightly", nil)))

		view := getTeamSLO(t, client)
		nightly := streamByKey(t, view.Evaluations[0], trtStreamNightly)
		ci := streamByKey(t, view.Evaluations[0], trtStreamCI)
		assert.Equal(t, 1, nightly.Accepted)
		assert.True(t, nightly.Met)
		require.NotNil(t, nightly.LastAcceptedAt)
		assert.False(t, ci.Met)
		assert.False(t, view.Evaluations[0].Met)

		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-ci-accepted", trtStreamCI, "Accepted", now.Add(-30*time.Minute), "", payloadDetails(t, "https://example.com/ci", nil)))
		view = getTeamSLO(t, client)
		assert.True(t, streamByKey(t, view.Evaluations[0], trtStreamCI).Met)
		assert.True(t, view.Evaluations[0].Met)
	}
}

func testTRTPayloadStreamsReplaceAndLink(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC()
		count := 4
		created := putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-b", trtStreamNightly, "Rejected", now.Add(-2*time.Hour), "second", payloadDetailsFull(t, "https://example.com/b", "https://example.com/b/analysis", "https://example.com/b/job", &count)))
		assert.Equal(t, "second", created.Notes)
		assert.Equal(t, "https://example.com/b/analysis", payloadDoc(t, created.Details).AnalysisURL)

		link := putSLOLinkChai(t, client, "e2e-b", map[string]string{
			"url":       "https://redhat.atlassian.net/browse/TRT-1",
			"link_type": "jira",
		})
		again := putSLOLinkChai(t, client, "e2e-b", map[string]string{
			"url":       "https://redhat.atlassian.net/browse/TRT-1",
			"link_type": "jira",
		})
		assert.Equal(t, link.ID, again.ID)

		replacedAt := now.Add(-30 * time.Minute).Truncate(time.Microsecond)
		replacedCount := 9
		replaced := putSLOItemDeveloper(t, client, mustSLOItemBody(t, "e2e-b", trtStreamCI, "Accepted", replacedAt, "", payloadDetailsFull(t, "https://example.com/replaced", "", "https://example.com/replaced/job", &replacedCount)))
		assert.Equal(t, created.ID, replaced.ID)
		assert.Equal(t, "developer", replaced.UpdatedBy)
		assert.Empty(t, replaced.Notes)
		assert.True(t, replaced.OccurredAt.Equal(replacedAt))
		assert.Equal(t, trtStreamCI, replaced.GroupKey)
		assert.Equal(t, "Accepted", replaced.Outcome)
		assert.Equal(t, 9, jobRecurringCount(t, replaced.Details))
		replacedDoc := payloadDoc(t, replaced.Details)
		assert.Equal(t, "https://example.com/replaced", replacedDoc.PayloadURL)
		assert.Equal(t, "https://example.com/replaced/job", replacedDoc.Jobs[0].URL)
		assert.Empty(t, replacedDoc.AnalysisURL)
		require.Len(t, replaced.Links, 1)
		assert.Equal(t, link.ID, replaced.Links[0].ID)

		view := getTeamSLO(t, client)
		require.Len(t, view.Items, 1)
		stored := itemByKey(t, view.Items, "e2e-b")
		require.NotNil(t, stored)
		assert.Equal(t, created.ID, stored.ID)
		assert.Equal(t, "developer", stored.UpdatedBy)
		assert.Empty(t, stored.Notes)
		assert.Equal(t, "Accepted", stored.Outcome)
		assert.Equal(t, trtStreamCI, stored.GroupKey)
		assert.True(t, stored.OccurredAt.Equal(replacedAt))
		assert.Equal(t, 9, jobRecurringCount(t, stored.Details))
		storedDoc := payloadDoc(t, stored.Details)
		assert.Equal(t, "https://example.com/replaced", storedDoc.PayloadURL)
		assert.Empty(t, storedDoc.AnalysisURL)
		require.Len(t, stored.Links, 1)
		assert.Equal(t, link.ID, stored.Links[0].ID)

		deleteSLOLink(t, client, "e2e-b", link.ID)
		resp, err := client.Delete(sloItemLinkPath("e2e-b", link.ID))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	}
}

func testTRTPayloadStreamsPrune(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		deleteWorkspaceItems(t, client)
		t.Cleanup(func() { deleteWorkspaceItems(t, client) })

		now := time.Now().UTC()
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-nightly-accepted", trtStreamNightly, "Accepted", now.Add(-time.Hour), "", payloadDetails(t, "https://example.com/nightly", nil)))
		// recent_payloads is 2, so two newer in-window rows have to exist before an
		// out-of-window row can leave the last-N set and be pruned.
		oldRejected := putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-old-rejected", trtStreamCI, "Rejected", now.Add(-72*time.Hour), "", payloadDetails(t, "https://example.com/old-r", nil)))
		require.Equal(t, "e2e-old-rejected", oldRejected.ItemKey)
		require.NotZero(t, oldRejected.ID)
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-old-accepted", trtStreamCI, "Accepted", now.Add(-48*time.Hour), "", payloadDetails(t, "https://example.com/old-a", nil)))
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-ci-pad-1", trtStreamCI, "Rejected", now.Add(-4*time.Hour), "", payloadDetails(t, "https://example.com/pad-1", nil)))
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-ci-pad-2", trtStreamCI, "Rejected", now.Add(-3*time.Hour), "", payloadDetails(t, "https://example.com/pad-2", nil)))

		waitForItem(t, client, "e2e-old-rejected", false)
		held := getTeamSLO(t, client)
		assert.Contains(t, itemKeys(held.Items), "e2e-old-accepted")
		assert.NotContains(t, itemKeys(held.Items), "e2e-old-rejected")
		ci := streamByKey(t, held.Evaluations[0], trtStreamCI)
		assert.Equal(t, 0, ci.Accepted)
		assert.False(t, ci.Met)
		require.NotNil(t, ci.LastAcceptedAt)
		assert.False(t, held.Evaluations[0].Met)

		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-ci-new", trtStreamCI, "Accepted", now.Add(-30*time.Minute), "", payloadDetails(t, "https://example.com/ci", nil)))
		waitForItem(t, client, "e2e-old-accepted", false)
		released := getTeamSLO(t, client)
		assert.NotContains(t, itemKeys(released.Items), "e2e-old-accepted")
		assert.NotContains(t, itemKeys(released.Items), "e2e-old-rejected")
		assert.Contains(t, itemKeys(released.Items), "e2e-ci-new")
		assert.Contains(t, itemKeys(released.Items), "e2e-ci-pad-1")
		ci = streamByKey(t, released.Evaluations[0], trtStreamCI)
		assert.Equal(t, 1, ci.Accepted)
		assert.True(t, ci.Met)
		assert.True(t, released.Evaluations[0].Met)
	}
}

func testSLODeveloperUpsert(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		item := putSLOItemDeveloper(t, client, mustSLOItemBody(t, "e2e-developer", trtStreamNightly, "Accepted", time.Now().UTC(), "from the ui", payloadDetails(t, "https://example.com/dev", nil)))
		assert.Equal(t, "developer", item.UpdatedBy)
		deleteSLOItem(t, client, item.ItemKey)
	}
}

func testSLOComponentOutage(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		outage := createOutage(t, client, trtIncidentsComponent, trtIncidentsSub)
		defer deleteOutage(t, client, trtIncidentsComponent, trtIncidentsSub, outage.ID)

		view := getTeamSLO(t, client)
		require.NotEmpty(t, view.SLOComponents)
		found := false
		for _, block := range view.SLOComponents {
			if block.Component != trtIncidentsComponent || block.SubComponent != trtIncidentsSub {
				continue
			}
			for _, active := range block.Outages {
				if active.ID == outage.ID {
					found = true
				}
			}
		}
		assert.True(t, found, "active TRT Incidents outage should appear on the team SLO")

		summary := getSLOSummary(t, client)
		require.Len(t, summary.Teams, 1)
		found = false
		for _, block := range summary.Teams[0].SLOComponents {
			for _, active := range block.Outages {
				if active.ID == outage.ID {
					found = true
				}
			}
		}
		assert.True(t, found, "active TRT Incidents outage should appear on the home SLO summary")
	}
}

func testSLOMissDoesNotCreateOutage(client *TestHTTPClient) func(*testing.T) {
	return func(t *testing.T) {
		before := outageIDs(getOutages(t, client, trtIncidentsComponent, trtIncidentsSub))
		putSLOItemChai(t, client, mustSLOItemBody(t, "e2e-miss", trtStreamNightly, "Rejected", time.Now().UTC(), "", payloadDetails(t, "https://example.com/miss", nil)))
		t.Cleanup(func() { deleteSLOItem(t, client, "e2e-miss") })

		after := getOutages(t, client, trtIncidentsComponent, trtIncidentsSub)
		assert.ElementsMatch(t, before, outageIDs(after))
	}
}

func assertSeededWorkspace(t *testing.T, view e2eTeamView) {
	t.Helper()
	assert.Equal(t, sloTeam, view.Team)
	require.NotNil(t, view.Workspace)
	streams := workspaceSettings(t, view.Workspace).Streams
	require.NotEmpty(t, streams)
	require.NotEmpty(t, view.Evaluations)
	ev := view.Evaluations[0]
	result := payloadResult(t, ev)
	require.Len(t, result.Streams, len(streams))
	require.NotEmpty(t, view.Items)
	if seed.MissIndex(len(streams)) >= 0 {
		assert.False(t, ev.Met)
	} else {
		assert.True(t, ev.Met)
	}

	for i, stream := range streams {
		group := streamByKey(t, ev, stream.Name)
		rows := itemsForStream(view.Items, stream.Name)
		require.GreaterOrEqual(t, len(rows), 2, stream.Name)
		assert.Equal(t, seed.UpdatedBy, rows[0].UpdatedBy)
		assert.Equal(t, payloadv1.OutcomePending, rows[0].Outcome)
		var details payloadv1.PayloadDetails
		require.NoError(t, json.Unmarshal(rows[0].Details, &details))
		assert.Contains(t, details.PayloadURL, stream.Name)
		assert.Empty(t, details.FinishedAt)
		rows = rows[1:]
		for _, row := range rows {
			assert.NotEqual(t, payloadv1.OutcomePending, row.Outcome)
		}
		switch seed.RoleAt(len(streams), i) {
		case seed.RoleMiss:
			assert.False(t, group.Met)
			assert.Equal(t, 0, group.Accepted)
			require.NotNil(t, group.LastAcceptedAt)
			assert.Equal(t, "Rejected", rows[0].Outcome)
		case seed.RoleRecentReject:
			assert.True(t, group.Met)
			assert.GreaterOrEqual(t, group.Accepted, 1)
			assert.Equal(t, "Rejected", rows[0].Outcome)
		default:
			assert.True(t, group.Met)
			assert.GreaterOrEqual(t, group.Accepted, 1)
			assert.Equal(t, "Accepted", rows[0].Outcome)
		}
	}

	outage := seedOutageIn(view.SLOComponents)
	require.NotNil(t, outage, "seeded TRT incident should be on the team SLO")
	assert.Equal(t, seed.OutageDescription, outage.Description)
	assert.Equal(t, types.SeverityDegraded, outage.Severity)

	for n, idx := range seed.JiraStreamIndexes(len(streams)) {
		row := newestRejectedView(view.Items, streams[idx].Name)
		require.NotNil(t, row, streams[idx].Name)
		assert.True(t, hasLink(row.Links, "jira", seed.JiraURL), streams[idx].Name)
		if n == 0 {
			assert.True(t, hasOutageLink(row.Links, outage.ID), streams[idx].Name)
		}
	}
}

func assertEvaluationsMatch(t *testing.T, team, summary []e2eEvaluation) {
	t.Helper()
	require.Len(t, summary, len(team))
	for i := range team {
		assert.Equal(t, team[i].Name, summary[i].Name)
		assert.Equal(t, team[i].Met, summary[i].Met)
		teamResult := payloadResult(t, team[i])
		summaryResult := payloadResult(t, summary[i])
		require.Len(t, summaryResult.Streams, len(teamResult.Streams))
		for j := range teamResult.Streams {
			assert.Equal(t, teamResult.Streams[j].Key, summaryResult.Streams[j].Key)
			assert.Equal(t, teamResult.Streams[j].Met, summaryResult.Streams[j].Met)
			assert.Equal(t, teamResult.Streams[j].Accepted, summaryResult.Streams[j].Accepted)
		}
	}
}

func seedOutageIn(blocks []e2eComponent) *types.Outage {
	for i := range blocks {
		for j := range blocks[i].Outages {
			if blocks[i].Outages[j].CreatedBy == seed.UpdatedBy {
				return &blocks[i].Outages[j]
			}
		}
	}
	return nil
}

func newestRejectedView(items []e2eItem, stream string) *e2eItem {
	var found *e2eItem
	for i := range items {
		item := &items[i]
		if item.GroupKey != stream || item.Outcome != "Rejected" {
			continue
		}
		if found == nil || item.OccurredAt.After(found.OccurredAt) {
			found = item
		}
	}
	return found
}

func hasLink(links []types.SLOWorkspaceLink, linkType, url string) bool {
	for _, link := range links {
		if link.LinkType == linkType && link.URL == url {
			return true
		}
	}
	return false
}

func hasOutageLink(links []types.SLOWorkspaceLink, outageID uint) bool {
	for _, link := range links {
		if link.LinkType == "outage" && link.OutageID != nil && *link.OutageID == outageID {
			return true
		}
	}
	return false
}

func getTeamSLO(t *testing.T, client *TestHTTPClient) e2eTeamView {
	t.Helper()
	return getTeamSLOPath(t, client, "/api/teams/"+sloTeam+"/slo")
}

func getTeamSLOPath(t *testing.T, client *TestHTTPClient, path string) e2eTeamView {
	t.Helper()
	resp, err := client.Get(path, false)
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var view e2eTeamView
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&view))
	return view
}

func getSLOSummary(t *testing.T, client *TestHTTPClient) e2eSummary {
	t.Helper()
	resp, err := client.Get("/api/teams/slo-summary", false)
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var summary e2eSummary
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&summary))
	return summary
}

func summaryTeamKeys(t *testing.T, client *TestHTTPClient) map[string]json.RawMessage {
	t.Helper()
	resp, err := client.Get("/api/teams/slo-summary", false)
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var body struct {
		Teams []map[string]json.RawMessage `json:"teams"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.NotEmpty(t, body.Teams)
	return body.Teams[0]
}

func putSLOItemChai(t *testing.T, client *TestHTTPClient, body []byte) e2eItem {
	t.Helper()
	resp, err := client.PutWithBearerToken(sloItemsPath, body, chaiBotSAToken, "chai-bot")
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var item e2eItem
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&item))
	return item
}

func putSLOItemDeveloper(t *testing.T, client *TestHTTPClient, body []byte) e2eItem {
	t.Helper()
	resp, err := client.Put(sloItemsPath, body)
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var item e2eItem
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&item))
	return item
}

func putSLOLinkChai(t *testing.T, client *TestHTTPClient, itemKey string, payload map[string]string) types.SLOWorkspaceLink {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	resp, err := client.PutWithBearerToken(sloItemPath(itemKey)+"/links", body, chaiBotSAToken, "chai-bot")
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
	var link types.SLOWorkspaceLink
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&link))
	return link
}

func deleteSLOItem(t *testing.T, client *TestHTTPClient, itemKey string) {
	t.Helper()
	resp, err := client.Delete(sloItemPath(itemKey))
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
}

func deleteSLOLink(t *testing.T, client *TestHTTPClient, itemKey string, linkID uint) {
	t.Helper()
	resp, err := client.Delete(sloItemLinkPath(itemKey, linkID))
	require.NoError(t, err)
	defer resp.Body.Close()
	requireStatus(t, resp, http.StatusOK)
}

func deleteWorkspaceItems(t *testing.T, client *TestHTTPClient) {
	t.Helper()
	view := getTeamSLO(t, client)
	for _, key := range itemKeys(view.Items) {
		// The pruner may remove a listed row before this DELETE runs.
		deleteSLOItemStatus(t, client, key, http.StatusOK, http.StatusNotFound)
	}
}

func deleteSLOItemStatus(t *testing.T, client *TestHTTPClient, itemKey string, allowed ...int) {
	t.Helper()
	resp, err := client.Delete(sloItemPath(itemKey))
	require.NoError(t, err)
	defer resp.Body.Close()
	for _, want := range allowed {
		if resp.StatusCode == want {
			return
		}
	}
	body, _ := io.ReadAll(resp.Body)
	t.Fatalf("status %d, want one of %v: %s", resp.StatusCode, allowed, body)
}

func sloItemPath(itemKey string) string {
	return sloItemsPath + "/" + trtPayloadKind + "/" + url.PathEscape(itemKey)
}

func sloItemLinkPath(itemKey string, linkID uint) string {
	return sloItemPath(itemKey) + "/links/" + strconvFormatUint(linkID)
}

func mustSLOItemBody(t *testing.T, itemKey, groupKey, outcome string, occurred time.Time, notes string, details json.RawMessage) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]interface{}{
		"kind":           trtPayloadKind,
		"schema_version": 1,
		"item_key":       itemKey,
		"group_key":      groupKey,
		"occurred_at":    occurred,
		"outcome":        outcome,
		"details":        details,
		"notes":          notes,
	})
	require.NoError(t, err)
	return body
}

func payloadDetailsWithQualifiers(t *testing.T, payloadURL string, qualifiers []payloadv1.PayloadQualifier) json.RawMessage {
	t.Helper()
	doc := payloadv1.PayloadDetails{
		PayloadURL: payloadURL,
		Qualifiers: qualifiers,
		Jobs:       []payloadv1.PayloadJob{},
	}
	body, err := json.Marshal(doc)
	require.NoError(t, err)
	return body
}

func payloadDetails(t *testing.T, payloadURL string, recurring *int) json.RawMessage {
	t.Helper()
	return payloadDetailsFull(t, payloadURL, "", payloadURL+"/job", recurring)
}

func payloadDetailsFull(t *testing.T, payloadURL, analysisURL, jobURL string, recurring *int) json.RawMessage {
	t.Helper()
	doc := payloadv1.PayloadDetails{
		PayloadURL:  payloadURL,
		AnalysisURL: analysisURL,
		Jobs: []payloadv1.PayloadJob{{
			Name:           "e2e-job",
			URL:            jobURL,
			State:          "failure",
			RecurringCount: recurring,
		}},
	}
	body, err := json.Marshal(doc)
	require.NoError(t, err)
	return body
}

func payloadDoc(t *testing.T, details json.RawMessage) payloadv1.PayloadDetails {
	t.Helper()
	var doc payloadv1.PayloadDetails
	require.NoError(t, json.Unmarshal(details, &doc))
	return doc
}

func jobRecurringCount(t *testing.T, details json.RawMessage) int {
	t.Helper()
	var doc payloadv1.PayloadDetails
	require.NoError(t, json.Unmarshal(details, &doc))
	require.NotEmpty(t, doc.Jobs)
	require.NotNil(t, doc.Jobs[0].RecurringCount)
	return *doc.Jobs[0].RecurringCount
}

func itemKeys(items []e2eItem) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.ItemKey)
	}
	return keys
}

func itemsForStream(items []e2eItem, stream string) []e2eItem {
	var out []e2eItem
	for _, item := range items {
		if item.GroupKey == stream {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].OccurredAt.After(out[j].OccurredAt)
	})
	return out
}

func itemByKey(t *testing.T, items []e2eItem, key string) *e2eItem {
	t.Helper()
	for i := range items {
		if items[i].ItemKey == key {
			return &items[i]
		}
	}
	return nil
}

func streamByKey(t *testing.T, ev e2eEvaluation, key string) e2eStream {
	t.Helper()
	for _, group := range payloadResult(t, ev).Streams {
		if group.Key == key {
			return group
		}
	}
	t.Fatalf("missing evaluation group %s", key)
	return e2eStream{}
}

func payloadResult(t *testing.T, ev e2eEvaluation) e2eResult {
	t.Helper()
	var result e2eResult
	require.NoError(t, json.Unmarshal(ev.Result, &result))
	return result
}

func workspaceSettings(t *testing.T, ws *e2eWorkspace) payloadv1.Settings {
	t.Helper()
	settings, err := payloadv1.ParseSettings(ws.Spec)
	require.NoError(t, err)
	return settings
}

func containsKey(keys []string, key string) bool {
	for _, item := range keys {
		if item == key {
			return true
		}
	}
	return false
}

func waitForItem(t *testing.T, client *TestHTTPClient, key string, present bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	err := wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, 45*time.Second, true, func(context.Context) (bool, error) {
		return containsKey(itemKeys(getTeamSLO(t, client).Items), key) == present, nil
	})
	require.NoError(t, err)
}

func outageIDs(outages []types.Outage) []uint {
	ids := make([]uint, 0, len(outages))
	for _, outage := range outages {
		ids = append(ids, outage.ID)
	}
	return ids
}

func requireStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode == want {
		return
	}
	body, _ := io.ReadAll(resp.Body)
	t.Fatalf("status %d, want %d: %s", resp.StatusCode, want, body)
}

func strconvFormatUint(id uint) string {
	return jsonNumber(id)
}

func jsonNumber(id uint) string {
	body, _ := json.Marshal(id)
	return string(body)
}
