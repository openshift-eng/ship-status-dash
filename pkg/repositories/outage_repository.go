package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"ship-status-dash/pkg/telemetry"
	"ship-status-dash/pkg/types"
)

// OutageRepository defines the interface for outage and reason database operations.
type OutageRepository interface {
	CreateOutage(outage *types.Outage, user string) error
	CreateReason(reason *types.Reason) error

	SaveOutage(outage *types.Outage, user string) error

	GetOutageByID(componentSlug, subComponentSlug string, outageID uint) (*types.Outage, error)
	GetOutagesForSubComponent(componentSlug, subComponentSlug string) ([]types.Outage, error)
	GetOutagesForComponent(componentSlug string, subComponentSlugs []string) ([]types.Outage, error)
	GetActiveOutagesForSubComponent(componentSlug, subComponentSlug string) ([]types.Outage, error)
	GetActiveOutagesForComponent(componentSlug string) ([]types.Outage, error)
	GetAllActiveOutages() ([]types.Outage, error)
	GetActiveOutagesCreatedBy(componentSlug, subComponentSlug, createdBy string) ([]types.Outage, error)
	GetActiveOutagesDiscoveredFrom(componentSlug, subComponentSlug, discoveredFrom string) ([]types.Outage, error)
	FindReopenableOutage(componentSlug, subComponentSlug, createdBy string, since time.Time, reasons []types.Reason) (*types.Outage, error)
	AppendOutageEvidence(outageID uint, reasons []types.Reason, links []types.OutageLink, user string) error

	GetOutagesDuring(queryStart, queryEnd time.Time, refs []types.SubComponentRef) ([]types.Outage, error)
	GetActiveSuspectedOutages(componentSlug, subComponentSlug string) ([]types.Outage, error)
	GetActiveSuspectedOutagesForComponent(componentSlug string) ([]types.Outage, error)
	GetStaleSuspectedOutages(cutoff time.Time) ([]types.Outage, error)

	GetOutageAuditLogs(outageID uint) ([]types.OutageAuditLog, error)

	DeleteOutage(outage *types.Outage, user string) error
}

// gormOutageRepository is a GORM implementation of OutageRepository.
type gormOutageRepository struct {
	db *gorm.DB
}

// excludeSuspected is a GORM scope that filters out suspected outages from general queries.
func excludeSuspected(db *gorm.DB) *gorm.DB {
	return db.Where("severity != ?", types.SeveritySuspected)
}

// NewGORMOutageRepository creates a new GORM-based OutageRepository.
func NewGORMOutageRepository(db *gorm.DB) OutageRepository {
	return &gormOutageRepository{db: db}
}

// roundOutageTimes truncates all time fields in an outage down to the nearest second.
func roundOutageTimes(outage *types.Outage) {
	outage.StartTime = outage.StartTime.Truncate(time.Second).UTC()
	if outage.EndTime.Valid {
		outage.EndTime = sql.NullTime{
			Time:  outage.EndTime.Time.Truncate(time.Second).UTC(),
			Valid: true,
		}
	}
	if outage.ConfirmedAt.Valid {
		outage.ConfirmedAt = sql.NullTime{
			Time:  outage.ConfirmedAt.Time.Truncate(time.Second).UTC(),
			Valid: true,
		}
	}
}

// CreateOutage creates a new outage record in the database.
func (r *gormOutageRepository) CreateOutage(outage *types.Outage, user string) error {
	roundOutageTimes(outage)
	return r.db.WithContext(context.WithValue(context.Background(), types.CurrentUserKey, user)).Create(outage).Error
}

// CreateReason creates a new reason record in the database.
func (r *gormOutageRepository) CreateReason(reason *types.Reason) error {
	return r.db.Create(reason).Error
}

// SaveOutage updates an existing outage record in the database.
// If the outage does not exist, it will be created.
func (r *gormOutageRepository) SaveOutage(outage *types.Outage, user string) error {
	roundOutageTimes(outage)
	return r.db.WithContext(context.WithValue(context.Background(), types.CurrentUserKey, user)).Save(outage).Error
}

// GetOutageByID retrieves a specific outage by ID for a component/sub-component combination.
// Returns gorm.ErrRecordNotFound if the outage is not found.
func (r *gormOutageRepository) GetOutageByID(componentSlug, subComponentSlug string, outageID uint) (_ *types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outage types.Outage
	err = r.db.Scopes(types.PreloadOutageDetails).Preload("Relationships.RelatedOutage").
		Where("id = ? AND component_name = ? AND sub_component_name = ?", outageID, componentSlug, subComponentSlug).
		First(&outage).Error
	return &outage, err
}

// GetOutagesForSubComponent retrieves all outages for a specific sub-component.
// Reasons are preloaded.
func (r *gormOutageRepository) GetOutagesForSubComponent(componentSlug, subComponentSlug string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	err = r.db.Scopes(types.PreloadReasons, excludeSuspected).
		Where("component_name = ? AND sub_component_name = ?", componentSlug, subComponentSlug).
		Order("start_time DESC").
		Find(&outages).Error
	return outages, err
}

// GetOutagesForComponent retrieves all outages for a component across multiple sub-components.
// Reasons are preloaded.
func (r *gormOutageRepository) GetOutagesForComponent(componentSlug string, subComponentSlugs []string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	err = r.db.Scopes(types.PreloadReasons, excludeSuspected).
		Where("component_name = ? AND sub_component_name IN ?", componentSlug, subComponentSlugs).
		Order("start_time DESC").
		Find(&outages).Error
	return outages, err
}

// GetActiveOutagesForSubComponent retrieves active confirmed outages for a specific sub-component.
func (r *gormOutageRepository) GetActiveOutagesForSubComponent(componentSlug, subComponentSlug string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	now := time.Now().UTC()
	err = r.db.Preload("Reports").Scopes(excludeSuspected).
		Where("component_name = ? AND sub_component_name = ? AND (end_time IS NULL OR end_time > ?)", componentSlug, subComponentSlug, now).
		Order("start_time DESC").
		Find(&outages).Error
	return outages, err
}

// GetActiveOutagesForComponent retrieves active confirmed outages for a component across all sub-components.
func (r *gormOutageRepository) GetActiveOutagesForComponent(componentSlug string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	now := time.Now().UTC()
	err = r.db.Scopes(excludeSuspected).Where("component_name = ? AND (end_time IS NULL OR end_time > ?)", componentSlug, now).
		Order("start_time DESC").
		Find(&outages).Error
	return outages, err
}

// GetAllActiveOutages retrieves every outage that is still considered active (end_time IS NULL OR end_time > now UTC).
func (r *gormOutageRepository) GetAllActiveOutages() (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	now := time.Now().UTC()
	err = r.db.Where("end_time IS NULL OR end_time > ?", now).
		Order("component_name, sub_component_name, start_time DESC").
		Find(&outages).Error
	return outages, err
}

// GetActiveSuspectedOutages retrieves active suspected outages for a sub-component.
func (r *gormOutageRepository) GetActiveSuspectedOutages(componentSlug, subComponentSlug string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	err = r.db.Preload("Reports").Where("component_name = ? AND sub_component_name = ? AND end_time IS NULL AND severity = ?",
		componentSlug, subComponentSlug, types.SeveritySuspected).
		Find(&outages).Error
	return outages, err
}

// GetActiveSuspectedOutagesForComponent retrieves active suspected outages across all sub-components of a component.
func (r *gormOutageRepository) GetActiveSuspectedOutagesForComponent(componentSlug string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage
	err = r.db.Preload("Reports").Where("component_name = ? AND end_time IS NULL AND severity = ?",
		componentSlug, types.SeveritySuspected).
		Find(&outages).Error
	return outages, err
}

// GetStaleSuspectedOutages returns active suspected outages that are stale: either their most
// recent report is older than cutoff, or they have no reports at all and their start_time
// predates the cutoff (covers bot-initiated suspected outages which have zero reports).
func (r *gormOutageRepository) GetStaleSuspectedOutages(cutoff time.Time) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outages []types.Outage

	hasStaleReports := r.db.Model(&types.OutageReport{}).
		Select("outage_id").
		Group("outage_id").
		Having("MAX(created_at) < ?", cutoff)

	hasAnyReports := r.db.Model(&types.OutageReport{}).
		Select("DISTINCT outage_id")

	err = r.db.
		Where("severity = ? AND end_time IS NULL", types.SeveritySuspected).
		Where("(id IN (?) OR (id NOT IN (?) AND start_time < ?))",
			hasStaleReports, hasAnyReports, cutoff).
		Find(&outages).Error
	return outages, err
}

// GetActiveOutagesCreatedBy retrieves all active outages for a specific component and sub-component
// that were created by the given creator. Note that the reasons are not considered here.
// An outage is considered active if its end_time is NULL.
func (r *gormOutageRepository) GetActiveOutagesCreatedBy(componentSlug, subComponentSlug, createdBy string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var activeOutages []types.Outage
	err = r.db.Scopes(types.PreloadReasons).Preload("Links").
		Where("component_name = ? AND sub_component_name = ? AND end_time IS NULL AND created_by = ?",
			componentSlug, subComponentSlug, createdBy).
		Find(&activeOutages).Error
	return activeOutages, err
}

// GetActiveOutagesDiscoveredFrom retrieves all active outages for a specific component and sub-component
// that were discovered from the given source. Note that the reasons are not considered here.
// An outage is considered active if its end_time is NULL.
func (r *gormOutageRepository) GetActiveOutagesDiscoveredFrom(componentSlug, subComponentSlug, discoveredFrom string) (_ []types.Outage, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var activeOutages []types.Outage
	err = r.db.
		Where("component_name = ? AND sub_component_name = ? AND end_time IS NULL AND discovered_from = ?",
			componentSlug, subComponentSlug, discoveredFrom).
		Find(&activeOutages).Error
	return activeOutages, err
}

// AppendOutageEvidence appends prefiltered evidence and audits both associations through the outage update hooks.
func (r *gormOutageRepository) AppendOutageEvidence(outageID uint, reasons []types.Reason, links []types.OutageLink, user string) error {
	if len(reasons) == 0 && len(links) == 0 {
		return nil
	}
	outage := types.Outage{Model: gorm.Model{ID: outageID}, Reasons: reasons, Links: links}
	return r.db.WithContext(context.WithValue(context.Background(), types.CurrentUserKey, user)).
		Model(&outage).Select("UpdatedAt", "Reasons", "Links").Updates(&outage).Error
}

// FindReopenableOutage returns the most recently-closed outage within the flap window that
// shares at least one probe reason (same Type and Check) with the incoming reasons, or nil if none found.
func (r *gormOutageRepository) FindReopenableOutage(componentSlug, subComponentSlug, createdBy string, since time.Time, reasons []types.Reason) (_ *types.Outage, err error) {
	if len(reasons) == 0 {
		return nil, nil
	}
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	reasonConds := make([]string, len(reasons))
	reasonArgs := make([]interface{}, 0, len(reasons)*2)
	for i, reason := range reasons {
		reasonConds[i] = "(r.type = ? AND r.check = ?)"
		reasonArgs = append(reasonArgs, reason.Type, reason.Check)
	}
	var outage types.Outage
	err = r.db.Scopes(types.PreloadReasons).Preload("Links").
		Joins("JOIN reasons r ON r.outage_id = outages.id AND r.deleted_at IS NULL").
		Where("outages.component_name = ? AND outages.sub_component_name = ? AND outages.created_by = ? AND outages.end_time IS NOT NULL AND outages.end_time >= ?",
			componentSlug, subComponentSlug, createdBy, since.UTC()).
		Where("("+strings.Join(reasonConds, " OR ")+")", reasonArgs...).
		Order("outages.end_time DESC").
		Limit(1).
		First(&outage).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &outage, err
}

// GetOutagesDuring returns outages that overlap the query window: start_time <= queryEnd and
// (end_time IS NULL OR end_time > queryStart). When queryStart equals queryEnd this matches "active at that instant".
// refs limits rows to the given (component_slug, sub_slug) pairs; empty refs returns an empty slice.
func (r *gormOutageRepository) GetOutagesDuring(queryStart, queryEnd time.Time, refs []types.SubComponentRef) (_ []types.Outage, err error) {
	if len(refs) == 0 {
		return []types.Outage{}, nil
	}
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.HistoryRead, &err)()
	qs := queryStart.UTC()
	qe := queryEnd.UTC()
	q := r.db.Scopes(types.PreloadReasons, excludeSuspected).
		Where("start_time <= ? AND (end_time IS NULL OR end_time > ?)", qe, qs)
	q = applyRefsFilter(q, refs)
	var outages []types.Outage
	if err := q.Order("start_time DESC").Find(&outages).Error; err != nil {
		return nil, fmt.Errorf("OutageRepository.GetOutagesDuring: query outages: %w", err)
	}
	return outages, nil
}

// applyRefsFilter restricts a query to rows matching any of the given (component, sub-component) pairs.
func applyRefsFilter(q *gorm.DB, refs []types.SubComponentRef) *gorm.DB {
	conds := make([]string, len(refs))
	args := make([]interface{}, 0, len(refs)*2)
	for i, ref := range refs {
		conds[i] = "(component_name = ? AND sub_component_name = ?)"
		args = append(args, ref.ComponentSlug, ref.SubSlug)
	}
	return q.Where("("+strings.Join(conds, " OR ")+")", args...)
}

func (r *gormOutageRepository) GetOutageAuditLogs(outageID uint) (_ []types.OutageAuditLog, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.OutageRead, &err)()
	var outageAuditLogs []types.OutageAuditLog
	err = r.db.Where("outage_id = ?", outageID).Order("created_at DESC").Find(&outageAuditLogs).Error
	return outageAuditLogs, err
}

// DeleteOutage deletes an outage from the database.
func (r *gormOutageRepository) DeleteOutage(outage *types.Outage, user string) error {
	return r.db.WithContext(context.WithValue(context.Background(), types.CurrentUserKey, user)).Delete(outage).Error
}
