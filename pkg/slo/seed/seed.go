// Package seed builds the local and e2e payload workspace from dashboard config.
package seed

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	"ship-status-dash/pkg/repositories"
	payloadv1 "ship-status-dash/pkg/slo/payloadstreams/v1"
	"ship-status-dash/pkg/types"
)

const (
	// UpdatedBy is stored on seeded workspace rows and the sample outage.
	UpdatedBy = "seed-slo"
	// JiraURL is the sample Jira link attached to the newest rejected payloads.
	JiraURL = "https://redhat.atlassian.net/browse/TRT-4120"
	// OutageDescription is the sample TRT incident created with the workspace.
	OutageDescription = "aws-ovn-upgrade blocking nightlies"

	upgradeJob = "e2e-aws-ovn-upgrade"
	metalJob   = "e2e-metal-ipi-ovn-serial"

	// noteDisruptionID is the shared cause on the two newest rejected payloads
	// of the first stream. The newest of those records a later pass on the upgrade job.
	noteDisruptionID = "trt-4120"

	// PruneCandidateItemKey is one rejected payload on the first stream.
	// PruneCandidateAgo sits a full day past the 24h retention window, so a long
	// e2e run cannot move the row back into the window or into the last-N set
	// while the rest of the seed is present.
	PruneCandidateItemKey = "prune-candidate"
	PruneCandidateAgo     = 48 * time.Hour
)

// Stream roles written by buildSeed. The first stream is a recent reject unless it
// is the miss. The miss stream is the third configured stream, or the last
// stream when fewer than three are configured.
const (
	RoleRecentReject = "recent_reject"
	RoleMet          = "met"
	RoleMiss         = "miss"
)

// metAcceptAgo staggers newest-accepted times for ordinary met streams.
var metAcceptAgo = []time.Duration{4 * time.Hour, 8 * time.Hour, 6 * time.Hour}

type payloadSpec struct {
	ago      time.Duration
	outcome  string
	jobs     []payloadv1.PayloadJob
	notes    []payloadv1.SharedCause
	itemNote string
	analysis bool
}

type seededItem struct {
	item  types.SLOWorkspaceItem
	links []types.SLOWorkspaceLink
}

// Apply writes sample rows for each workspace this binary knows how to seed.
func Apply(db *gorm.DB, repo repositories.SLOWorkspaceRepository, cfg *types.DashboardConfig) error {
	seeded := false
	for i := range cfg.TeamSLOs {
		sloCfg := &cfg.TeamSLOs[i]
		ws := sloCfg.Workspace()
		if ws == nil {
			continue
		}
		switch {
		case ws.Kind == payloadv1.Kind && ws.SchemaVersion == payloadv1.SchemaVersion:
			settings, err := payloadv1.ParseSettings(ws.Spec)
			if err != nil {
				return fmt.Errorf("team %s: %w", sloCfg.Team, err)
			}
			var component, sub string
			if len(sloCfg.SLOComponents) > 0 {
				component, sub, err = SLOComponent(cfg, sloCfg.Team)
				if err != nil {
					return err
				}
			}
			if err := seedPayloadStreams(db, repo, sloCfg.Team, settings, component, sub); err != nil {
				return err
			}
			seeded = true
		default:
			return fmt.Errorf("no seeder for workspace %s v%d", ws.Kind, ws.SchemaVersion)
		}
	}
	if !seeded {
		return fmt.Errorf("no workspace in config")
	}
	return nil
}

// TRTPayloadSettings returns the team and payload_streams v1 settings named in config.
func TRTPayloadSettings(cfg *types.DashboardConfig) (string, payloadv1.Settings, error) {
	for i := range cfg.TeamSLOs {
		sloCfg := &cfg.TeamSLOs[i]
		ws := sloCfg.Workspace()
		if ws == nil || ws.Kind != payloadv1.Kind || ws.SchemaVersion != payloadv1.SchemaVersion {
			continue
		}
		settings, err := payloadv1.ParseSettings(ws.Spec)
		if err != nil {
			return "", payloadv1.Settings{}, fmt.Errorf("team %s: %w", sloCfg.Team, err)
		}
		return sloCfg.Team, settings, nil
	}
	return "", payloadv1.Settings{}, fmt.Errorf("no payload_streams v1 workspace in config")
}

// buildSeed returns the payload rows for the configured streams.
func buildSeed(now time.Time, team string, streams []payloadv1.Stream, recent int) ([]seededItem, error) {
	now = now.UTC()
	metN := 0
	var out []seededItem
	for i, stream := range streams {
		var specs []payloadSpec
		switch RoleAt(len(streams), i) {
		case RoleMiss:
			specs = missSpecs(recent)
		case RoleRecentReject:
			specs = recentRejectSpecs(recent)
		default:
			specs = metSpecs(recent, metAcceptAgo[metN%len(metAcceptAgo)])
			metN++
		}
		pending := payloadSpec{ago: 15 * time.Minute, outcome: payloadv1.OutcomePending}
		if i == 0 {
			pending.jobs = []payloadv1.PayloadJob{failedJob(upgradeJob, "")}
		}
		specs = append(specs, pending)
		for _, spec := range specs {
			item, err := itemFor(now, team, stream, spec)
			if err != nil {
				return nil, err
			}
			out = append(out, seededItem{item: item})
		}
	}
	if len(streams) > 0 {
		item, err := itemFor(now, team, streams[0], payloadSpec{ago: PruneCandidateAgo, outcome: payloadv1.OutcomeRejected})
		if err != nil {
			return nil, err
		}
		item.ItemKey = PruneCandidateItemKey
		out = append(out, seededItem{item: item})
	}
	return out, nil
}

// MissIndex is the configured stream that misses the SLO. The third stream
// matches the current local list. Shorter lists use the last stream.
func MissIndex(n int) int {
	if n >= 3 {
		return 2
	}
	if n >= 2 {
		return n - 1
	}
	return -1
}

func recentRejectSpecs(n int) []payloadSpec {
	sharedUpgrade := failedJob(upgradeJob, "7/7 children disrupted.", noteDisruptionID)
	// itemFor fills tag and URL from the next payload in the stream.
	sharedUpgrade.LaterPass = &payloadv1.LaterPass{}
	sharedMetal := failedJob(metalJob, "Serial suite timed out.", noteDisruptionID)
	singleUpgrade := failedJob(upgradeJob, "7/7 children disrupted.", noteDisruptionID)
	withPass := specWithJobs(2*time.Hour, payloadv1.OutcomeRejected, true, sharedUpgrade, sharedMetal)
	withPass.itemNote = "OVN disruption is blocking this payload. The metal failure looks related."
	specs := []payloadSpec{
		withPass,
		{
			ago:      4 * time.Hour,
			outcome:  payloadv1.OutcomeRejected,
			analysis: true,
			jobs: []payloadv1.PayloadJob{
				failedJob(upgradeJob, "7/7 children disrupted."),
				failedJob(metalJob, "Serial suite timed out."),
				failedJob("e2e-gcp-ovn", "Install timed out."),
				failedJob("e2e-aws-ovn-serial", "Disruption above the allowed budget."),
			},
		},
		{ago: 6 * time.Hour, outcome: payloadv1.OutcomeAccepted},
		specWithJobs(12*time.Hour, payloadv1.OutcomeRejected, true, singleUpgrade),
		{ago: 20 * time.Hour, outcome: payloadv1.OutcomeAccepted},
	}
	// The leading rows are the demo rejects. recent_payloads is often 2, which
	// would drop the accept that keeps this stream met. Keep that accept.
	fitted := fitSpecs(specs, n, 2)
	if !specsIncludeAccept(fitted) {
		for _, spec := range specs {
			if spec.outcome == payloadv1.OutcomeAccepted {
				fitted = append(fitted, spec)
				break
			}
		}
	}
	return applyStreaks(fitted)
}

func specsIncludeAccept(specs []payloadSpec) bool {
	for _, spec := range specs {
		if spec.outcome == payloadv1.OutcomeAccepted {
			return true
		}
	}
	return false
}

func metSpecs(n int, acceptAgo time.Duration) []payloadSpec {
	upgrade := failedJob(upgradeJob, "Same disruption as TRT-4120. Not infra.")
	metal := failedJob(metalJob, "Likely flake. Watching next payload.")
	specs := []payloadSpec{
		{ago: acceptAgo, outcome: payloadv1.OutcomeAccepted},
		{ago: acceptAgo + 6*time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{upgrade, metal}, analysis: true},
		{ago: acceptAgo + 10*time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{upgrade}, analysis: true},
		{ago: acceptAgo + 14*time.Hour, outcome: payloadv1.OutcomeAccepted},
		{ago: acceptAgo + 16*time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{metal}, analysis: true},
	}
	return applyStreaks(fitSpecs(specs, n, 1))
}

func missSpecs(n int) []payloadSpec {
	if n < 1 {
		n = 1
	}
	upgrade := failedJob(upgradeJob, "Backport candidate. Waiting on 5.1 fix.")
	metal := failedJob(metalJob, "Likely flake. Watching next payload.")
	rejects := []payloadSpec{
		{ago: 3 * time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{upgrade}, analysis: true},
		{ago: 9 * time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{upgrade}, analysis: true},
		{ago: 15 * time.Hour, outcome: payloadv1.OutcomeRejected},
		{ago: 21 * time.Hour, outcome: payloadv1.OutcomeRejected, jobs: []payloadv1.PayloadJob{metal}, analysis: true},
	}
	for len(rejects) < n-1 {
		rejects = append(rejects, payloadSpec{
			ago:     time.Duration(3+6*len(rejects)) * time.Hour,
			outcome: payloadv1.OutcomeRejected,
		})
	}
	if n == 1 {
		return []payloadSpec{{ago: 32 * time.Hour, outcome: payloadv1.OutcomeAccepted}}
	}
	out := append([]payloadSpec{}, rejects[:n-1]...)
	out = append(out, payloadSpec{ago: 32 * time.Hour, outcome: payloadv1.OutcomeAccepted})
	return applyStreaks(out)
}

// fitSpecs keeps the leading rows that carry the SLO shape, then pads so each
// stream fills the configured recent_payloads list.
func fitSpecs(specs []payloadSpec, n, keep int) []payloadSpec {
	if n < keep {
		n = keep
	}
	for len(specs) < n {
		specs = append(specs, payloadSpec{
			ago:     specs[len(specs)-1].ago + 4*time.Hour,
			outcome: payloadv1.OutcomeRejected,
		})
	}
	return specs[:n]
}

func itemFor(now time.Time, team string, stream payloadv1.Stream, spec payloadSpec) (types.SLOWorkspaceItem, error) {
	occurred := now.Add(-spec.ago).UTC()
	name := stream.Name
	tag := name + "-" + occurred.Format("2006-01-02-150405")
	jobs := append([]payloadv1.PayloadJob(nil), spec.jobs...)
	if jobs == nil {
		jobs = []payloadv1.PayloadJob{}
	}
	fillLaterPasses(jobs, name, occurred)
	doc := payloadv1.PayloadDetails{
		PayloadURL:   fmt.Sprintf("https://%s.ocp.releases.ci.openshift.org/releasestream/%s/release/%s", stream.ReleaseController, name, tag),
		Qualifiers:   seedQualifiers(stream, spec.ago),
		SharedCauses: spec.notes,
		Jobs:         jobs,
	}
	if spec.outcome != payloadv1.OutcomePending {
		doc.FinishedAt = occurred.Format(time.RFC3339)
	}
	if spec.analysis {
		doc.AnalysisURL = fmt.Sprintf("https://storage.googleapis.com/test-platform-results-public/payload-agent/%s.html", tag)
	}
	details, err := json.Marshal(doc)
	if err != nil {
		return types.SLOWorkspaceItem{}, err
	}
	if err := doc.Validate(); err != nil {
		return types.SLOWorkspaceItem{}, fmt.Errorf("seed %s: %w", tag, err)
	}
	return types.SLOWorkspaceItem{
		Team:          team,
		Kind:          payloadv1.Kind,
		SchemaVersion: payloadv1.SchemaVersion,
		ItemKey:       tag,
		GroupKey:      name,
		OccurredAt:    occurred,
		Outcome:       spec.outcome,
		Details:       details,
		Notes:         spec.itemNote,
		UpdatedBy:     UpdatedBy,
	}, nil
}

// RoleAt reports which payload pattern buildSeed writes for stream index i.
func RoleAt(streamCount, index int) string {
	switch {
	case index == MissIndex(streamCount):
		return RoleMiss
	case index == 0:
		return RoleRecentReject
	default:
		return RoleMet
	}
}

// JiraStreamIndexes are the streams that receive a sample Jira link.
// The first of these also receives the sample outage link.
func JiraStreamIndexes(streamCount int) []int {
	if streamCount < 1 {
		return nil
	}
	indexes := []int{0}
	if miss := MissIndex(streamCount); miss > 0 {
		indexes = append(indexes, miss)
	}
	return indexes
}

// attachSampleLinks adds a Jira link to the newest rejected payload on the first
// stream and on the miss stream, and an outage link on the first of those.
func attachSampleLinks(seeded []seededItem, streams []payloadv1.Stream, outageURL string, outageID uint) {
	for n, streamIdx := range JiraStreamIndexes(len(streams)) {
		if streamIdx >= len(streams) {
			continue
		}
		row := newestRejected(seeded, streams[streamIdx].Name)
		if row < 0 {
			continue
		}
		seeded[row].links = append(seeded[row].links, types.SLOWorkspaceLink{
			URL:      JiraURL,
			LinkType: "jira",
		})
		if n == 0 && outageURL != "" && outageID != 0 {
			id := outageID
			seeded[row].links = append(seeded[row].links, types.SLOWorkspaceLink{
				URL:      outageURL,
				LinkType: "outage",
				OutageID: &id,
			})
			addIncidentLink(&seeded[row].item, outageURL)
		}
	}
}

func newestRejected(seeded []seededItem, stream string) int {
	found := -1
	for i := range seeded {
		item := seeded[i].item
		if item.GroupKey != stream || item.Outcome != payloadv1.OutcomeRejected {
			continue
		}
		if found < 0 || item.OccurredAt.After(seeded[found].item.OccurredAt) {
			found = i
		}
	}
	return found
}

// SLOComponent returns the slug pair for the team's first listed slo_component.
func SLOComponent(cfg *types.DashboardConfig, team string) (string, string, error) {
	teamCfg := cfg.TeamSLOByTeam(team)
	if teamCfg == nil || len(teamCfg.SLOComponents) == 0 {
		return "", "", fmt.Errorf("team %s has no slo component", team)
	}
	component := cfg.GetComponentBySlug(teamCfg.SLOComponents[0])
	if component == nil || !component.SLOComponent || len(component.Subcomponents) == 0 {
		return "", "", fmt.Errorf("team %s slo component %s is missing", team, teamCfg.SLOComponents[0])
	}
	return component.Slug, component.Subcomponents[0].Slug, nil
}

func seedPayloadStreams(db *gorm.DB, repo repositories.SLOWorkspaceRepository, team string, settings payloadv1.Settings, component, sub string) error {
	existing, err := repo.ListByTeam(team)
	if err != nil {
		return err
	}
	var drop []uint
	for _, item := range existing {
		if item.Kind == payloadv1.Kind {
			drop = append(drop, item.ID)
		}
	}
	if err := repo.DeleteItems(drop); err != nil {
		return err
	}

	now := time.Now()
	seeded, err := buildSeed(now, team, settings.Streams, settings.RecentPayloads)
	if err != nil {
		return err
	}
	if component != "" {
		outageID, outageURL, err := replaceSeedOutage(db, component, sub, now)
		if err != nil {
			return err
		}
		attachSampleLinks(seeded, settings.Streams, outageURL, outageID)
	}
	for i := range seeded {
		stored, err := repo.UpsertItem(&seeded[i].item)
		if err != nil {
			return err
		}
		for j := range seeded[i].links {
			link := seeded[i].links[j]
			link.ItemID = stored.ID
			if _, err := repo.AddLink(&link); err != nil {
				return err
			}
		}
	}
	return nil
}

func replaceSeedOutage(db *gorm.DB, component, sub string, now time.Time) (uint, string, error) {
	repo := repositories.NewGORMOutageRepository(db)
	var existing []types.Outage
	if err := db.Where("component_name = ? AND sub_component_name = ? AND created_by = ?", component, sub, UpdatedBy).Find(&existing).Error; err != nil {
		return 0, "", err
	}
	for i := range existing {
		if err := repo.DeleteOutage(&existing[i], UpdatedBy); err != nil {
			return 0, "", err
		}
	}

	started := now.Add(-14 * time.Hour).UTC()
	outage := &types.Outage{
		ComponentName:    component,
		SubComponentName: sub,
		Severity:         types.SeverityDegraded,
		StartTime:        started,
		Description:      OutageDescription,
		DiscoveredFrom:   UpdatedBy,
		CreatedBy:        UpdatedBy,
		ConfirmedAt:      sql.NullTime{Time: started, Valid: true},
	}
	if err := repo.CreateOutage(outage, UpdatedBy); err != nil {
		return 0, "", err
	}
	if err := repositories.NewGORMOutageLinkRepository(db).AddOutageLink(&types.OutageLink{
		OutageID:    outage.ID,
		URL:         JiraURL,
		LinkType:    types.LinkTypeJira,
		Description: "TRT-4120",
	}); err != nil {
		return 0, "", err
	}
	return outage.ID, fmt.Sprintf("/%s/%s/outages/%d", component, sub, outage.ID), nil
}

// applyStreaks sets recurring_count from consecutive older failures of the same job.
// An accepted payload ends the run. When the newest payload was accepted, no row
// in the stream keeps a streak badge.
func applyStreaks(specs []payloadSpec) []payloadSpec {
	if len(specs) == 0 {
		return specs
	}
	if specs[0].outcome == payloadv1.OutcomeAccepted {
		for i := range specs {
			for j := range specs[i].jobs {
				specs[i].jobs[j].RecurringCount = nil
			}
		}
		return specs
	}
	for i := range specs {
		for j := range specs[i].jobs {
			name := specs[i].jobs[j].Name
			count := 0
			for k := i; k < len(specs); k++ {
				if specs[k].outcome == payloadv1.OutcomeAccepted || !jobFailed(specs[k], name) {
					break
				}
				count++
			}
			if count >= 2 {
				n := count
				specs[i].jobs[j].RecurringCount = &n
				continue
			}
			specs[i].jobs[j].RecurringCount = nil
		}
	}
	return specs
}

func jobFailed(spec payloadSpec, name string) bool {
	for _, job := range spec.jobs {
		if job.Name == name && job.State == "failure" {
			return true
		}
	}
	return false
}

func specWithJobs(ago time.Duration, outcome string, analysis bool, jobs ...payloadv1.PayloadJob) payloadSpec {
	return payloadSpec{
		ago:      ago,
		outcome:  outcome,
		jobs:     jobs,
		notes:    notesForJobs(jobs),
		analysis: analysis,
	}
}

func notesForJobs(jobs []payloadv1.PayloadJob) []payloadv1.SharedCause {
	var notes []payloadv1.SharedCause
	seen := map[string]bool{}
	for _, job := range jobs {
		for _, id := range job.NoteIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			notes = append(notes, payloadNote(id))
		}
	}
	return notes
}

func payloadNote(id string) payloadv1.SharedCause {
	switch id {
	case noteDisruptionID:
		return payloadv1.SharedCause{
			ID:   id,
			Text: "Same disruption as TRT-4120. Not infra.",
			Links: []payloadv1.SharedCauseLink{{
				Label: "Jira",
				URL:   JiraURL,
			}},
		}
	default:
		return payloadv1.SharedCause{ID: id}
	}
}

// seedQualifiers stamps dtk and fips chips. The pass, fail, and pending mix
// rotates with the stream and payload age so the sample page is not one pair.
func seedQualifiers(stream payloadv1.Stream, ago time.Duration) []payloadv1.PayloadQualifier {
	patterns := [][2]string{
		{payloadv1.QualifierFailed, payloadv1.QualifierPassed},
		{payloadv1.QualifierPassed, payloadv1.QualifierPassed},
		{payloadv1.QualifierPassed, payloadv1.QualifierFailed},
		{payloadv1.QualifierFailed, payloadv1.QualifierFailed},
		{payloadv1.QualifierPending, payloadv1.QualifierPassed},
		{payloadv1.QualifierFailed, payloadv1.QualifierPending},
	}
	pair := patterns[qualifierSlot(stream.Name, ago)%len(patterns)]
	page := fmt.Sprintf(
		"https://%s.ocp.releases.ci.openshift.org/releasestream/%s/qualifier",
		stream.ReleaseController, stream.Name,
	)
	return []payloadv1.PayloadQualifier{
		{ID: "driver-toolkit", Name: "dtk", State: pair[0], URL: page + "/driver-toolkit"},
		{ID: "fips", Name: "fips", State: pair[1], URL: page + "/fips"},
	}
}

func qualifierSlot(name string, ago time.Duration) int {
	slot := int(ago / time.Hour)
	for _, r := range name {
		slot += int(r)
	}
	if slot < 0 {
		return -slot
	}
	return slot
}

// fillLaterPasses stamps a sample later_pass onto jobs that opted in.
// The tag is the next payload in the same stream, one hour after this failure.
func fillLaterPasses(jobs []payloadv1.PayloadJob, stream string, occurred time.Time) {
	laterAt := occurred.Add(time.Hour).UTC()
	tag := stream + "-" + laterAt.Format("2006-01-02-150405")
	for i := range jobs {
		if jobs[i].LaterPass == nil {
			continue
		}
		jobs[i].LaterPass = &payloadv1.LaterPass{
			Tag: tag,
			URL: "https://prow.ci.openshift.org/view/gs/test-platform-results-public/logs/" + jobs[i].Name + "/" + tag,
		}
	}
}

func addIncidentLink(item *types.SLOWorkspaceItem, outageURL string) {
	var doc payloadv1.PayloadDetails
	if err := json.Unmarshal(item.Details, &doc); err != nil {
		return
	}
	for i := range doc.SharedCauses {
		if doc.SharedCauses[i].ID != noteDisruptionID {
			continue
		}
		doc.SharedCauses[i].Links = append(doc.SharedCauses[i].Links, payloadv1.SharedCauseLink{
			Label: "incident",
			URL:   outageURL,
		})
	}
	details, err := json.Marshal(doc)
	if err != nil {
		return
	}
	item.Details = details
}

func failedJob(name, notes string, noteIDs ...string) payloadv1.PayloadJob {
	return payloadv1.PayloadJob{
		Name:    name,
		URL:     "https://prow.ci.openshift.org/view/gs/test-platform-results-public/logs/" + name,
		State:   "failure",
		Notes:   notes,
		NoteIDs: noteIDs,
	}
}
