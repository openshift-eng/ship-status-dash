package repositories

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ship-status-dash/pkg/telemetry"
	"ship-status-dash/pkg/types"
)

// ComponentPingRepository defines the interface for component report ping database operations.
type ComponentPingRepository interface {
	UpsertComponentReportPing(componentSlug, subComponentSlug string, timestamp time.Time) error
	MarkReportPersisted(componentSlug, subComponentSlug string, timestamp time.Time) error
	ListPersistedReportPings(ctx context.Context) ([]types.ComponentReportPing, error)
	GetLastPingTime(componentSlug, subComponentSlug string) (*time.Time, error)
	GetMostRecentPingTimeForAnySubComponent(componentSlug string) (*time.Time, error)
}

// gormComponentPingRepository is a GORM implementation of ComponentPingRepository.
type gormComponentPingRepository struct {
	db *gorm.DB
}

// NewGORMComponentPingRepository creates a new GORM-based ComponentPingRepository.
func NewGORMComponentPingRepository(db *gorm.DB) ComponentPingRepository {
	return &gormComponentPingRepository{db: db}
}

// UpsertComponentReportPing advances a live ping only for a newer timestamp.
// A soft-deleted ping still reserves its unique key and cannot be updated.
func (r *gormComponentPingRepository) UpsertComponentReportPing(componentSlug, subComponentSlug string, timestamp time.Time) (err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.ReportPingWrite, &err)()
	ping := types.ComponentReportPing{
		ComponentName:    componentSlug,
		SubComponentName: subComponentSlug,
		Time:             timestamp,
	}

	result := r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "component_name"}, {Name: "sub_component_name"}},
		DoUpdates: clause.AssignmentColumns([]string{"time", "updated_at"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("component_report_pings.time < excluded.time AND component_report_pings.deleted_at IS NULL")}},
	}).Create(&ping)
	if result.Error != nil || result.RowsAffected != 0 {
		return result.Error
	}

	var livePing types.ComponentReportPing
	if err := r.db.Select("id").Where("component_name = ? AND sub_component_name = ?", componentSlug, subComponentSlug).Take(&livePing).Error; err != nil {
		return fmt.Errorf("verify live report ping after upsert for component %q, sub-component %q: %w", componentSlug, subComponentSlug, err)
	}
	return nil
}

// MarkReportPersisted advances the durable timestamp without changing the last receipt time.
// The ping must already exist and not be soft-deleted.
func (r *gormComponentPingRepository) MarkReportPersisted(componentSlug, subComponentSlug string, timestamp time.Time) (err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.ReportMarkWrite, &err)()
	result := r.db.Model(&types.ComponentReportPing{}).
		Where("component_name = ? AND sub_component_name = ?", componentSlug, subComponentSlug).
		UpdateColumn("persisted_at", gorm.Expr("CASE WHEN persisted_at IS NULL OR persisted_at < ? THEN ? ELSE persisted_at END", timestamp, timestamp))
	if result.Error == nil && result.RowsAffected != 1 {
		return fmt.Errorf("report ping row not found when marking persistence for component %q, sub-component %q", componentSlug, subComponentSlug)
	}
	return result.Error
}

// ListPersistedReportPings returns the component keys and durable timestamps of live pings with a persisted report.
func (r *gormComponentPingRepository) ListPersistedReportPings(ctx context.Context) (pings []types.ComponentReportPing, err error) {
	defer telemetry.ObserveDB(r.db.Statement.Context, telemetry.ReportCacheRead, &err)()
	err = r.db.WithContext(ctx).Select("component_name", "sub_component_name", "persisted_at").
		Where("persisted_at IS NOT NULL").Find(&pings).Error
	return pings, err
}

// GetLastPingTime retrieves the last ping time for a component/sub-component combination.
// Returns nil if no ping record exists.
func (r *gormComponentPingRepository) GetLastPingTime(componentSlug, subComponentSlug string) (*time.Time, error) {
	var ping types.ComponentReportPing
	err := r.db.Where("component_name = ? AND sub_component_name = ?", componentSlug, subComponentSlug).First(&ping).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ping.Time, nil
}

// GetMostRecentPingTimeForAnySubComponent retrieves the most recent ping time for any sub-component of a component.
// Returns nil if no ping record exists.
func (r *gormComponentPingRepository) GetMostRecentPingTimeForAnySubComponent(componentSlug string) (*time.Time, error) {
	var ping types.ComponentReportPing
	err := r.db.Where("component_name = ?", componentSlug).Order("time DESC").First(&ping).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ping.Time, nil
}
