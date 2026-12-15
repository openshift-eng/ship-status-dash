package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"ship-status-dash/pkg/types"
)

// PayloadDetails is the payload_streams schema version 1 document.
type PayloadDetails struct {
	PayloadURL  string `json:"payload_url"`
	AnalysisURL string `json:"analysis_url,omitempty"`
	FinishedAt  string `json:"finished_at,omitempty"`
	// ControllerVerdict is the release controller's decision (Accepted, Rejected,
	// or Failed) and may stay on a completed row. On a Pending row it must be
	// Rejected and paired with AnalysisStatus, marking a payload the controller
	// rejected while payload-agent analysis runs.
	ControllerVerdict string             `json:"controller_verdict,omitempty"`
	AnalysisStatus    string             `json:"analysis_status,omitempty"`
	Qualifiers        []PayloadQualifier `json:"qualifiers,omitempty"`
	SharedCauses      []SharedCause      `json:"shared_causes,omitempty"`
	Jobs              []PayloadJob       `json:"jobs"`
}

// PayloadQualifier is one release-controller qualifier chip on a payload.
type PayloadQualifier struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"url"`
}

// SharedCauseLink is one labeled URL on a shared cause.
type SharedCauseLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// SharedCause is one explanation shared by jobs on a payload.
type SharedCause struct {
	ID    string            `json:"id"`
	Text  string            `json:"text"`
	URL   string            `json:"url,omitempty"`
	Links []SharedCauseLink `json:"links,omitempty"`
}

// LaterPass is a newer payload where this job succeeded.
type LaterPass struct {
	Tag string `json:"tag"`
	URL string `json:"url"`
}

// PayloadJob is one blocking job on a payload_streams v1 row.
type PayloadJob struct {
	Name           string     `json:"name"`
	URL            string     `json:"url"`
	State          string     `json:"state"`
	Notes          string     `json:"notes,omitempty"`
	NoteIDs        []string   `json:"note_ids,omitempty"`
	LaterPass      *LaterPass `json:"later_pass,omitempty"`
	RecurringCount *int       `json:"recurring_count,omitempty"`
}

// DecodeDetails parses a payload_streams v1 document.
func DecodeDetails(details []byte) (PayloadDetails, error) {
	if len(bytes.TrimSpace(details)) == 0 {
		return PayloadDetails{}, fmt.Errorf("details is required")
	}
	dec := json.NewDecoder(bytes.NewReader(details))
	dec.DisallowUnknownFields()
	var doc PayloadDetails
	if err := dec.Decode(&doc); err != nil {
		return PayloadDetails{}, fmt.Errorf("invalid payload_streams v1 details: %w", err)
	}
	if dec.More() {
		return PayloadDetails{}, fmt.Errorf("invalid payload_streams v1 details: trailing data")
	}
	if err := rejectBlankOptionalEnums(details, doc); err != nil {
		return PayloadDetails{}, err
	}
	return doc, nil
}

// rejectBlankOptionalEnums rejects null or empty controller_verdict and
// analysis_status. Decoding into strings cannot tell those apart from omission,
// and the schema only allows omission or the exact enum values.
func rejectBlankOptionalEnums(details []byte, doc PayloadDetails) error {
	var present struct {
		ControllerVerdict json.RawMessage `json:"controller_verdict"`
		AnalysisStatus    json.RawMessage `json:"analysis_status"`
	}
	if err := json.Unmarshal(details, &present); err != nil {
		return fmt.Errorf("invalid payload_streams v1 details: %w", err)
	}
	if present.ControllerVerdict != nil && doc.ControllerVerdict == "" {
		return fmt.Errorf("controller_verdict must be %s when present", controllerVerdictValues)
	}
	if present.AnalysisStatus != nil && doc.AnalysisStatus == "" {
		return fmt.Errorf("analysis_status must be %s when present", AnalysisPending)
	}
	return nil
}

// Validate checks a decoded payload_streams v1 document.
func (d PayloadDetails) Validate() error {
	if strings.TrimSpace(d.PayloadURL) == "" {
		return fmt.Errorf("payload_url is required")
	}
	if finished := strings.TrimSpace(d.FinishedAt); finished != "" {
		if _, err := time.Parse(time.RFC3339, finished); err != nil {
			return fmt.Errorf("finished_at must be RFC3339")
		}
	}
	if d.Jobs == nil {
		return fmt.Errorf("jobs is required")
	}
	if err := validateQualifiers(d.Qualifiers); err != nil {
		return err
	}
	if err := d.validateAnalysisPending(); err != nil {
		return err
	}
	noteIDs := make(map[string]struct{}, len(d.SharedCauses))
	for i, note := range d.SharedCauses {
		id := note.ID
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("shared_causes[%d].id is required", i)
		}
		if id != strings.TrimSpace(id) {
			return fmt.Errorf("shared_causes[%d].id must not have surrounding whitespace", i)
		}
		if strings.TrimSpace(note.Text) == "" {
			return fmt.Errorf("shared_causes[%d].text is required", i)
		}
		if _, ok := noteIDs[id]; ok {
			return fmt.Errorf("shared_causes[%d].id %q is duplicated", i, id)
		}
		noteIDs[id] = struct{}{}
		for j, link := range note.Links {
			if strings.TrimSpace(link.Label) == "" {
				return fmt.Errorf("shared_causes[%d].links[%d].label is required", i, j)
			}
			if strings.TrimSpace(link.URL) == "" {
				return fmt.Errorf("shared_causes[%d].links[%d].url is required", i, j)
			}
		}
	}
	for i, job := range d.Jobs {
		if strings.TrimSpace(job.Name) == "" {
			return fmt.Errorf("jobs[%d].name is required", i)
		}
		if strings.TrimSpace(job.URL) == "" {
			return fmt.Errorf("jobs[%d].url is required", i)
		}
		if strings.TrimSpace(job.State) == "" {
			return fmt.Errorf("jobs[%d].state is required", i)
		}
		if job.RecurringCount != nil && *job.RecurringCount < 0 {
			return fmt.Errorf("jobs[%d].recurring_count must be >= 0", i)
		}
		if job.LaterPass != nil {
			if strings.TrimSpace(job.LaterPass.Tag) == "" {
				return fmt.Errorf("jobs[%d].later_pass.tag is required", i)
			}
			if strings.TrimSpace(job.LaterPass.URL) == "" {
				return fmt.Errorf("jobs[%d].later_pass.url is required", i)
			}
		}
		for j, id := range job.NoteIDs {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("jobs[%d].note_ids[%d] is required", i, j)
			}
			if id != strings.TrimSpace(id) {
				return fmt.Errorf("jobs[%d].note_ids[%d] must not have surrounding whitespace", i, j)
			}
			if _, ok := noteIDs[id]; !ok {
				return fmt.Errorf("jobs[%d].note_ids[%d] %q does not match a shared cause", i, j, id)
			}
		}
	}
	return nil
}

const (
	OutcomePending  = "Pending"
	OutcomeAccepted = "Accepted"
	OutcomeRejected = "Rejected"
)

// VerdictFailed is the release controller phase for a payload that could not be
// built or verified. Accepted and Rejected verdicts reuse the outcome constants.
const VerdictFailed = "Failed"

// AnalysisPending is the analysis_status for a payload-agent job that has not finished.
const AnalysisPending string = "Pending"

const controllerVerdictValues = "Accepted, Rejected, or Failed"

// validControllerVerdict mirrors the terminal release controller phases. The
// verdict is independent of the SLO outcome, which may differ after analysis.
func validControllerVerdict(verdict string) bool {
	switch verdict {
	case OutcomeAccepted, OutcomeRejected, VerdictFailed:
		return true
	default:
		return false
	}
}

func (d PayloadDetails) validateAnalysisPending() error {
	if d.ControllerVerdict != "" && !validControllerVerdict(d.ControllerVerdict) {
		return fmt.Errorf("controller_verdict must be %s", controllerVerdictValues)
	}
	if d.AnalysisStatus != "" && d.AnalysisStatus != AnalysisPending {
		return fmt.Errorf("analysis_status must be %s", AnalysisPending)
	}
	if d.AnalysisStatus != "" && d.ControllerVerdict == "" {
		return fmt.Errorf("analysis_status requires controller_verdict")
	}
	if d.AnalysisStatus != "" && d.ControllerVerdict != OutcomeRejected {
		return fmt.Errorf("analysis_status requires controller_verdict %s", OutcomeRejected)
	}
	return nil
}

// AwaitingAnalysis reports whether a stored Pending row is a completed payload
// the release controller rejected while its payload-agent job still runs.
// These rows are not in-flight payloads, so the newest-pending rule does not apply.
func AwaitingAnalysis(item types.SLOWorkspaceItem) bool {
	if item.Outcome != OutcomePending || len(item.Details) == 0 {
		return false
	}
	var doc PayloadDetails
	if err := json.Unmarshal(item.Details, &doc); err != nil {
		return false
	}
	return doc.ControllerVerdict == OutcomeRejected && doc.AnalysisStatus == AnalysisPending
}

const (
	QualifierPassed   = "Passed"
	QualifierFailed   = "Failed"
	QualifierPending  = "Pending"
	QualifierAccepted = "Accepted"
	QualifierRejected = "Rejected"
)

func validQualifierState(state string) bool {
	switch state {
	case QualifierPassed, QualifierFailed, QualifierPending, QualifierAccepted, QualifierRejected:
		return true
	default:
		return false
	}
}

func validateQualifiers(qualifiers []PayloadQualifier) error {
	seen := make(map[string]struct{}, len(qualifiers))
	for i, qualifier := range qualifiers {
		id := qualifier.ID
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("qualifiers[%d].id is required", i)
		}
		if id != strings.TrimSpace(id) {
			return fmt.Errorf("qualifiers[%d].id must not have surrounding whitespace", i)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("qualifiers[%d].id %q is duplicated", i, id)
		}
		seen[id] = struct{}{}
		name := qualifier.Name
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("qualifiers[%d].name is required", i)
		}
		if name != strings.TrimSpace(name) {
			return fmt.Errorf("qualifiers[%d].name must not have surrounding whitespace", i)
		}
		if !validQualifierState(qualifier.State) {
			return fmt.Errorf("qualifiers[%d].state is invalid", i)
		}
		if err := validateQualifierURL(i, qualifier.URL); err != nil {
			return err
		}
	}
	return nil
}

func validateQualifierURL(index int, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("qualifiers[%d].url is required", index)
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("qualifiers[%d].url must be an absolute http or https URL", index)
	}
	return nil
}

// ValidateDetails decodes details and checks the payload_streams v1 document.
func ValidateDetails(details []byte) error {
	_, err := decodeAndValidate(details)
	return err
}

// ValidateItem checks details together with the row outcome. A completed row
// may keep any controller_verdict, but analysis_status is only for a Pending row
// awaiting analysis, and a Pending row with a verdict must be a Rejected payload
// awaiting analysis.
func ValidateItem(outcome string, details []byte) error {
	doc, err := decodeAndValidate(details)
	if err != nil {
		return err
	}
	if doc.AnalysisStatus != "" && outcome != OutcomePending {
		return fmt.Errorf("analysis_status requires outcome %s", OutcomePending)
	}
	if outcome == OutcomePending && doc.ControllerVerdict != "" && doc.ControllerVerdict != OutcomeRejected {
		return fmt.Errorf("controller_verdict on a %s row must be %s", OutcomePending, OutcomeRejected)
	}
	if outcome == OutcomePending && doc.ControllerVerdict != "" && doc.AnalysisStatus == "" {
		return fmt.Errorf("controller_verdict on a %s row requires analysis_status", OutcomePending)
	}
	return nil
}

func decodeAndValidate(details []byte) (PayloadDetails, error) {
	doc, err := DecodeDetails(details)
	if err != nil {
		return PayloadDetails{}, err
	}
	return doc, doc.Validate()
}
