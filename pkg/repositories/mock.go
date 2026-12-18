package repositories

import (
	"context"
	"time"

	"gorm.io/gorm"

	"ship-status-dash/pkg/types"
)

// MockOutageRepository is a mock implementation of OutageRepository for testing.
type MockOutageRepository struct {
	ActiveOutages      []types.Outage
	ActiveOutagesError error
	SaveOutageError    error
	CreateReasonError  error
	CreateOutageError  error
	TransactionError   error
	DeleteOutageError  error
	CreateReasonFn     func(*types.Reason)
	CreateOutageFn     func(*types.Outage)
	SaveOutageFn       func(*types.Outage)
	TransactionFn      func(func(OutageRepository) error) error
	// Captured data for assertions
	SavedOutages   []*types.Outage
	CreatedReasons []*types.Reason
	CreatedOutages []*types.Outage
	DeletedOutages []*types.Outage
	SaveCount      int
	// Mock data for queries
	OutagesForComponent       []types.Outage
	OutagesForSubComponent    []types.Outage
	OutageByID                *types.Outage
	OutageByIDFn              func(string, string, uint) (*types.Outage, error)
	OutageByIDError           error
	ActiveOutagesForSubComp   []types.Outage
	ActiveOutagesForComponent []types.Outage
	AllActiveOutages          []types.Outage
	OutageAuditLogs           []types.OutageAuditLog
	RecentlyClosedOutages     []types.Outage
	FindReopenableOutageFn    func(string, string, string, time.Time, []types.Reason) (*types.Outage, error)
}

func (m *MockOutageRepository) GetOutagesDuring(queryStart, queryEnd time.Time, refs []types.SubComponentRef) ([]types.Outage, error) {
	return []types.Outage{}, nil
}

func (m *MockOutageRepository) GetOutageAuditLogs(outageID uint) ([]types.OutageAuditLog, error) {
	return m.OutageAuditLogs, nil
}

// MockComponentPingRepository is a mock implementation of ComponentPingRepository for testing.
type MockComponentPingRepository struct {
	UpsertError           error
	MarkReportPersistedFn func(string, string, time.Time) error
	UpsertFn              func(string, string, time.Time)
	LastPingTimes         map[string]*time.Time // key format: "componentSlug/subComponentSlug"
	GetLastPingError      error
	// Captured data for assertions
	UpsertedPings []struct {
		ComponentSlug    string
		SubComponentSlug string
		Timestamp        time.Time
	}
}

func (m *MockOutageRepository) GetActiveOutagesCreatedBy(componentSlug, subComponentSlug, createdBy string) ([]types.Outage, error) {
	if m.ActiveOutagesError != nil {
		return nil, m.ActiveOutagesError
	}
	return m.ActiveOutages, nil
}

func (m *MockOutageRepository) AppendOutageEvidence(outageID uint, reasons []types.Reason, links []types.OutageLink, user string) error {
	return nil
}

// FindReopenableOutage simulates the SQL join by filtering RecentlyClosedOutages on
// component, sub-component, creator, flap window, and reason overlap.
func (m *MockOutageRepository) FindReopenableOutage(componentSlug, subComponentSlug, createdBy string, since time.Time, reasons []types.Reason) (*types.Outage, error) {
	if m.FindReopenableOutageFn != nil {
		return m.FindReopenableOutageFn(componentSlug, subComponentSlug, createdBy, since, reasons)
	}
	for i := range m.RecentlyClosedOutages {
		outage := &m.RecentlyClosedOutages[i]
		if outage.ComponentName != componentSlug || outage.SubComponentName != subComponentSlug || outage.CreatedBy != createdBy {
			continue
		}
		if !outage.EndTime.Valid || outage.EndTime.Time.Before(since) {
			continue
		}
		for _, existing := range outage.Reasons {
			for _, incoming := range reasons {
				if existing.Type == incoming.Type && existing.Check == incoming.Check {
					matched := *outage
					return &matched, nil
				}
			}
		}
	}
	return nil, nil
}

func (m *MockOutageRepository) GetActiveOutagesDiscoveredFrom(componentSlug, subComponentSlug, discoveredFrom string) ([]types.Outage, error) {
	if m.ActiveOutagesError != nil {
		return nil, m.ActiveOutagesError
	}
	return m.ActiveOutages, nil
}

func (m *MockOutageRepository) SaveOutage(outage *types.Outage, user string) error {
	m.SaveCount++
	outageCopy := *outage
	m.SavedOutages = append(m.SavedOutages, &outageCopy)
	if m.SaveOutageFn != nil {
		m.SaveOutageFn(outage)
	}
	return m.SaveOutageError
}

func (m *MockOutageRepository) CreateReason(reason *types.Reason) error {
	reasonCopy := *reason
	m.CreatedReasons = append(m.CreatedReasons, &reasonCopy)
	if m.CreateReasonFn != nil {
		m.CreateReasonFn(reason)
	}
	return m.CreateReasonError
}

func (m *MockOutageRepository) CreateOutage(outage *types.Outage, user string) error {
	outageCopy := *outage
	m.CreatedOutages = append(m.CreatedOutages, &outageCopy)
	if m.CreateOutageFn != nil {
		m.CreateOutageFn(outage)
	}
	return m.CreateOutageError
}

func (m *MockOutageRepository) Transaction(fn func(OutageRepository) error) error {
	if m.TransactionError != nil {
		return m.TransactionError
	}
	if m.TransactionFn != nil {
		return m.TransactionFn(fn)
	}
	return fn(m)
}

func (m *MockOutageRepository) GetOutagesForComponent(componentSlug string, subComponentSlugs []string) ([]types.Outage, error) {
	return m.OutagesForComponent, nil
}

func (m *MockOutageRepository) GetOutagesForSubComponent(componentSlug, subComponentSlug string) ([]types.Outage, error) {
	return m.OutagesForSubComponent, nil
}

func (m *MockOutageRepository) GetOutageByID(componentSlug, subComponentSlug string, outageID uint) (*types.Outage, error) {
	if m.OutageByIDError != nil {
		return nil, m.OutageByIDError
	}
	if m.OutageByIDFn != nil {
		return m.OutageByIDFn(componentSlug, subComponentSlug, outageID)
	}
	if m.OutageByID == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return m.OutageByID, nil
}

func (m *MockOutageRepository) GetActiveOutagesForSubComponent(componentSlug, subComponentSlug string) ([]types.Outage, error) {
	return m.ActiveOutagesForSubComp, nil
}

func (m *MockOutageRepository) GetActiveOutagesForComponent(componentSlug string) ([]types.Outage, error) {
	return m.ActiveOutagesForComponent, nil
}

func (m *MockOutageRepository) GetAllActiveOutages() ([]types.Outage, error) {
	if m.ActiveOutagesError != nil {
		return nil, m.ActiveOutagesError
	}
	return m.AllActiveOutages, nil
}

func (m *MockOutageRepository) GetActiveSuspectedOutages(componentSlug, subComponentSlug string) ([]types.Outage, error) {
	return nil, nil
}

func (m *MockOutageRepository) GetActiveSuspectedOutagesForComponent(componentSlug string) ([]types.Outage, error) {
	return nil, nil
}

func (m *MockOutageRepository) GetStaleSuspectedOutages(cutoff time.Time) ([]types.Outage, error) {
	return nil, nil
}

func (m *MockOutageRepository) DeleteOutage(outage *types.Outage, user string) error {
	outageCopy := *outage
	m.DeletedOutages = append(m.DeletedOutages, &outageCopy)
	return m.DeleteOutageError
}

// MockTriageNoteRepository is a mock implementation of TriageNoteRepository.
type MockTriageNoteRepository struct {
	AddTriageNoteError    error
	GetTriageNoteError    error
	UpdateTriageNoteError error
	DeleteTriageNoteError error

	AddedTriageNotes []*types.TriageNote
	TriageNoteByID   *types.TriageNote

	AddTriageNoteFn    func(*types.TriageNote) error
	GetTriageNoteFn    func(uint, uint) (*types.TriageNote, error)
	UpdateTriageNoteFn func(uint, uint, string) (*types.TriageNote, error)
	DeleteTriageNoteFn func(uint, uint) error
}

func (m *MockTriageNoteRepository) AddTriageNote(note *types.TriageNote) error {
	if m.AddTriageNoteFn != nil {
		return m.AddTriageNoteFn(note)
	}
	noteCopy := *note
	m.AddedTriageNotes = append(m.AddedTriageNotes, &noteCopy)
	return m.AddTriageNoteError
}

func (m *MockTriageNoteRepository) ListTriageNotes(_ uint) ([]types.TriageNote, error) {
	return nil, nil
}

func (m *MockTriageNoteRepository) GetTriageNote(outageID, noteID uint) (*types.TriageNote, error) {
	if m.GetTriageNoteFn != nil {
		return m.GetTriageNoteFn(outageID, noteID)
	}
	if m.GetTriageNoteError != nil {
		return nil, m.GetTriageNoteError
	}
	return m.TriageNoteByID, nil
}

func (m *MockTriageNoteRepository) UpdateTriageNote(outageID, noteID uint, body string) (*types.TriageNote, error) {
	if m.UpdateTriageNoteFn != nil {
		return m.UpdateTriageNoteFn(outageID, noteID, body)
	}
	if m.UpdateTriageNoteError != nil {
		return nil, m.UpdateTriageNoteError
	}
	return m.TriageNoteByID, nil
}

func (m *MockTriageNoteRepository) DeleteTriageNote(outageID, noteID uint) error {
	if m.DeleteTriageNoteFn != nil {
		return m.DeleteTriageNoteFn(outageID, noteID)
	}
	return m.DeleteTriageNoteError
}

// MockOutageLinkRepository is a mock implementation of OutageLinkRepository.
type MockOutageLinkRepository struct {
	AddOutageLinkError    error
	GetOutageLinkError    error
	UpdateOutageLinkError error
	DeleteOutageLinkError error

	AddedOutageLinks []*types.OutageLink
	OutageLinkByID   *types.OutageLink

	AddOutageLinkFn    func(*types.OutageLink) error
	GetOutageLinkFn    func(uint, uint) (*types.OutageLink, error)
	UpdateOutageLinkFn func(uint, uint, string, types.LinkType, string) (*types.OutageLink, error)
	DeleteOutageLinkFn func(uint, uint) error
}

func (m *MockOutageLinkRepository) AddOutageLink(link *types.OutageLink) error {
	if m.AddOutageLinkFn != nil {
		return m.AddOutageLinkFn(link)
	}
	linkCopy := *link
	m.AddedOutageLinks = append(m.AddedOutageLinks, &linkCopy)
	return m.AddOutageLinkError
}

func (m *MockOutageLinkRepository) ListOutageLinks(_ uint) ([]types.OutageLink, error) {
	return nil, nil
}

func (m *MockOutageLinkRepository) GetOutageLink(outageID, linkID uint) (*types.OutageLink, error) {
	if m.GetOutageLinkFn != nil {
		return m.GetOutageLinkFn(outageID, linkID)
	}
	if m.GetOutageLinkError != nil {
		return nil, m.GetOutageLinkError
	}
	return m.OutageLinkByID, nil
}

func (m *MockOutageLinkRepository) UpdateOutageLink(outageID, linkID uint, url string, linkType types.LinkType, description string) (*types.OutageLink, error) {
	if m.UpdateOutageLinkFn != nil {
		return m.UpdateOutageLinkFn(outageID, linkID, url, linkType, description)
	}
	if m.UpdateOutageLinkError != nil {
		return nil, m.UpdateOutageLinkError
	}
	return m.OutageLinkByID, nil
}

func (m *MockOutageLinkRepository) DeleteOutageLink(outageID, linkID uint) error {
	if m.DeleteOutageLinkFn != nil {
		return m.DeleteOutageLinkFn(outageID, linkID)
	}
	return m.DeleteOutageLinkError
}

func (m *MockComponentPingRepository) UpsertComponentReportPing(componentSlug, subComponentSlug string, timestamp time.Time) error {
	m.UpsertedPings = append(m.UpsertedPings, struct {
		ComponentSlug    string
		SubComponentSlug string
		Timestamp        time.Time
	}{componentSlug, subComponentSlug, timestamp})
	if m.UpsertFn != nil {
		m.UpsertFn(componentSlug, subComponentSlug, timestamp)
	}
	return m.UpsertError
}

func (m *MockComponentPingRepository) MarkReportPersisted(componentSlug, subComponentSlug string, timestamp time.Time) error {
	if m.MarkReportPersistedFn != nil {
		return m.MarkReportPersistedFn(componentSlug, subComponentSlug, timestamp)
	}
	return nil
}

func (m *MockComponentPingRepository) ListPersistedReportPings(context.Context) ([]types.ComponentReportPing, error) {
	return nil, nil
}

func (m *MockComponentPingRepository) GetLastPingTime(componentSlug, subComponentSlug string) (*time.Time, error) {
	if m.GetLastPingError != nil {
		return nil, m.GetLastPingError
	}
	if m.LastPingTimes == nil {
		return nil, nil
	}
	key := componentSlug + "/" + subComponentSlug
	return m.LastPingTimes[key], nil
}

func (m *MockComponentPingRepository) GetMostRecentPingTimeForAnySubComponent(componentSlug string) (*time.Time, error) {
	if m.GetLastPingError != nil {
		return nil, m.GetLastPingError
	}
	if m.LastPingTimes == nil {
		return nil, nil
	}
	var mostRecent *time.Time
	for _, pingTime := range m.LastPingTimes {
		if pingTime != nil && (mostRecent == nil || pingTime.After(*mostRecent)) {
			mostRecent = pingTime
		}
	}
	return mostRecent, nil
}

// MockSlackThreadRepository is a mock implementation of SlackThreadRepository for testing.
type MockSlackThreadRepository struct {
	CreateThreadError      error
	GetThreadsError        error
	GetThreadError         error
	UpdateThreadError      error
	CreateThreadFn         func(*types.SlackThread)
	UpdateThreadFn         func(*types.SlackThread)
	ThreadsForOutage       []types.SlackThread
	ThreadForOutageChannel *types.SlackThread
	CreatedThreads         []*types.SlackThread
	UpdatedThreads         []*types.SlackThread
}

func (m *MockSlackThreadRepository) CreateThread(thread *types.SlackThread) error {
	threadCopy := *thread
	m.CreatedThreads = append(m.CreatedThreads, &threadCopy)
	if m.CreateThreadFn != nil {
		m.CreateThreadFn(thread)
	}
	return m.CreateThreadError
}

func (m *MockSlackThreadRepository) GetThreadsForOutage(outageID uint) ([]types.SlackThread, error) {
	if m.GetThreadsError != nil {
		return nil, m.GetThreadsError
	}
	return m.ThreadsForOutage, nil
}

func (m *MockSlackThreadRepository) GetThreadForOutageAndChannel(outageID uint, channel string) (*types.SlackThread, error) {
	if m.GetThreadError != nil {
		return nil, m.GetThreadError
	}
	if m.ThreadForOutageChannel == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return m.ThreadForOutageChannel, nil
}

func (m *MockSlackThreadRepository) UpdateThread(thread *types.SlackThread) error {
	threadCopy := *thread
	m.UpdatedThreads = append(m.UpdatedThreads, &threadCopy)
	if m.UpdateThreadFn != nil {
		m.UpdateThreadFn(thread)
	}
	return m.UpdateThreadError
}

// MockOutageRelationshipRepository is a mock implementation of OutageRelationshipRepository.
type MockOutageRelationshipRepository struct {
	AddError    error
	DeleteError error

	AddFn    func(*types.OutageRelationship) (*types.OutageRelationship, error)
	DeleteFn func(uint, uint) error

	Added []*types.OutageRelationship
	Items []types.OutageRelationship
}

func (m *MockOutageRelationshipRepository) AddOutageRelationship(rel *types.OutageRelationship) (*types.OutageRelationship, error) {
	if m.AddFn != nil {
		return m.AddFn(rel)
	}
	if m.AddError != nil {
		return nil, m.AddError
	}
	relCopy := *rel
	m.Added = append(m.Added, &relCopy)
	return &relCopy, nil
}

func (m *MockOutageRelationshipRepository) ListOutageRelationships(_ uint) ([]types.OutageRelationship, error) {
	return m.Items, nil
}

func (m *MockOutageRelationshipRepository) GetOutageRelationship(outageID, relationshipID uint) (*types.OutageRelationship, error) {
	for _, item := range m.Items {
		if item.ID == relationshipID && item.OutageID == outageID {
			return &item, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (m *MockOutageRelationshipRepository) DeleteOutageRelationship(outageID, relationshipID uint) error {
	if m.DeleteFn != nil {
		return m.DeleteFn(outageID, relationshipID)
	}
	return m.DeleteError
}

// TestConfig creates a test DashboardConfig for testing.
func TestConfig(autoResolve, requiresConfirmation bool) *types.DashboardConfig {
	subComponent := types.SubComponent{
		Slug: "test-subcomponent",
		Monitoring: &types.Monitoring{
			AutoResolve:      autoResolve,
			ComponentMonitor: "test-monitor",
		},
		RequiresConfirmation: requiresConfirmation,
	}
	return &types.DashboardConfig{
		Components: []*types.Component{
			{
				Slug:          "test-component",
				Subcomponents: []types.SubComponent{subComponent},
				Owners: []types.Owner{
					{ServiceAccount: "test-sa"},
				},
			},
		},
	}
}
