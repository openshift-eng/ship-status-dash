package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	apimachineryerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"

	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/outage"
	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/types"
)

const (
	ComponentMonitor = "component-monitor"

	defaultMonitorOutageDescription = "Component monitor detected outage"

	// flapWindow is the lookback period for finding recently-closed outages to reopen.
	// Outages from the same probe that recur within this window are treated as the same issue.
	flapWindow = 1 * time.Hour
)

var errMonitorEvidenceAppend = errors.New("append monitor evidence")

// ComponentMonitorReportProcessor handles the business logic for processing component monitor reports.
type ComponentMonitorReportProcessor struct {
	outageManager outage.OutageManager
	pingRepo      repositories.ComponentPingRepository
	configManager *config.Manager[types.DashboardConfig]
	logger        *logrus.Logger
	metrics       *dashboardMetrics
}

type reportEntryProcessor struct {
	*ComponentMonitorReportProcessor
	writeFailed bool
}

func (p *ComponentMonitorReportProcessor) recordEntries(outcome string, count int) {
	if p.metrics != nil && count > 0 {
		p.metrics.reportEntries.WithLabelValues(outcome).Add(float64(count))
	}
}

// NewComponentMonitorReportProcessor creates a new processor instance.
func NewComponentMonitorReportProcessor(outageManager outage.OutageManager, pingRepo repositories.ComponentPingRepository, configManager *config.Manager[types.DashboardConfig], logger *logrus.Logger, metrics *dashboardMetrics) *ComponentMonitorReportProcessor {
	return &ComponentMonitorReportProcessor{
		outageManager: outageManager,
		pingRepo:      pingRepo,
		configManager: configManager,
		logger:        logger,
		metrics:       metrics,
	}
}

func (p *ComponentMonitorReportProcessor) ValidateRequest(req *types.ComponentMonitorReportRequest, serviceAccount string) error {
	var errors []error
	for _, status := range req.Statuses {
		// Component must exist
		component := p.configManager.Get().GetComponentBySlug(status.ComponentSlug)
		if component == nil {
			errors = append(errors, fmt.Errorf("component not found: %s", status.ComponentSlug))
			continue
		}

		// Service account must be an owner of the component
		serviceAccountIsOwner := false
		for _, owner := range component.Owners {
			if owner.ServiceAccount == "" {
				continue
			}
			if owner.ServiceAccount == serviceAccount {
				serviceAccountIsOwner = true
				break
			}
		}
		if !serviceAccountIsOwner {
			errors = append(errors, fmt.Errorf("service account %s is not an owner of component %s", serviceAccount, status.ComponentSlug))
			continue
		}

		// Sub-component must exist
		subComponent := component.GetSubComponentBySlug(status.SubComponentSlug)
		if subComponent == nil {
			errors = append(errors, fmt.Errorf("sub-component not found: %s/%s", status.ComponentSlug, status.SubComponentSlug))
			continue
		}

		// This component-monitor instance must be configured for the sub-component
		if subComponent.Monitoring == nil || subComponent.Monitoring.ComponentMonitor != req.ComponentMonitor {
			errors = append(errors, fmt.Errorf("improper component monitor source: %s for: %s/%s", req.ComponentMonitor, status.ComponentSlug, status.SubComponentSlug))
		}

		for index, reason := range status.Reasons {
			if err := reason.Type.Validate(); err != nil {
				errors = append(errors, fmt.Errorf("%s/%s reasons[%d]: %w", status.ComponentSlug, status.SubComponentSlug, index, err))
			}
			if strings.TrimSpace(reason.Check) == "" {
				errors = append(errors, fmt.Errorf("%s/%s reasons[%d]: check must not be blank", status.ComponentSlug, status.SubComponentSlug, index))
			}
		}
	}

	return apimachineryerrors.NewAggregate(errors)
}

// Process processes a component monitor report request.
// All components and sub-components are assumed to be valid (validated in the API layer).
func (p *ComponentMonitorReportProcessor) Process(req *types.ComponentMonitorReportRequest) error {
	logger := p.logger.WithFields(logrus.Fields{
		"component_monitor": req.ComponentMonitor,
		"status_count":      len(req.Statuses),
	})

	var processingErrors []error
	visited := 0
	defer func() { p.recordEntries(reportSkipped, len(req.Statuses)-visited) }()
	for _, status := range req.Statuses {
		visited++
		statusLogger := logger.WithFields(logrus.Fields{
			"component":     status.ComponentSlug,
			"sub_component": status.SubComponentSlug,
			"status":        string(status.Status),
		})

		component := p.configManager.Get().GetComponentBySlug(status.ComponentSlug)
		if component == nil {
			// This should never happen, since the request validation should have caught this.
			processingErrors = append(processingErrors, fmt.Errorf("component not found: %s", status.ComponentSlug))
			p.recordEntries(reportFailed, 1)
			break
		}

		subComponent := component.GetSubComponentBySlug(status.SubComponentSlug)
		if subComponent == nil {
			// This should never happen, since the request validation should have caught this.
			processingErrors = append(processingErrors, fmt.Errorf("sub-component not found: %s/%s", status.ComponentSlug, status.SubComponentSlug))
			p.recordEntries(reportFailed, 1)
			break
		}
		if subComponent.Monitoring == nil || subComponent.Monitoring.ComponentMonitor != req.ComponentMonitor {
			p.recordEntries(reportSkipped, 1)
			continue
		}

		now := time.Now()
		if err := p.pingRepo.UpsertComponentReportPing(status.ComponentSlug, status.SubComponentSlug, now); err != nil {
			statusLogger.WithField("error", err).Error("Failed to upsert component report ping")
			processingErrors = append(processingErrors, err)
			p.recordEntries(reportFailed, 1)
			break
		}

		// Any report, healthy or not, proves the monitor is reporting again.
		entry := &reportEntryProcessor{ComponentMonitorReportProcessor: p}
		entry.resolveAbsentReportOutages(status, req.ComponentMonitor, subComponent, now, statusLogger)

		var err error
		if subComponent.Monitoring.OutagePerReason {
			err = entry.processPerReason(status, req.ComponentMonitor, subComponent, now, statusLogger)
		} else {
			err = entry.processSingleOutage(status, req.ComponentMonitor, subComponent, now, statusLogger)
		}
		if err != nil {
			p.recordEntries(reportFailed, 1)
			processingErrors = append(processingErrors, err)
			if !errors.Is(err, errMonitorEvidenceAppend) {
				break
			}
			continue
		}
		switch {
		case entry.writeFailed:
			p.recordEntries(reportFailed, 1)
		case status.Status != types.StatusHealthy && (status.Status.ToSeverity() == "" || len(status.Reasons) == 0):
			p.recordEntries(reportSkipped, 1)
		default:
			if err := p.pingRepo.MarkReportPersisted(status.ComponentSlug, status.SubComponentSlug, now); err != nil {
				statusLogger.WithError(err).Error("Failed to mark report entry persisted")
				p.recordEntries(reportFailed, 1)
			} else {
				p.recordEntries(reportPersisted, 1)
			}
		}
	}

	return errors.Join(processingErrors...)
}

func monitorOutageDescription(results string) string {
	if results == "" {
		return defaultMonitorOutageDescription
	}
	return results
}

// processSingleOutage keeps at most one active outage created by this monitor for the sub-component.
// It assumes one in-flight report per sub-component (one monitor, one request at a time).
func (p *reportEntryProcessor) processSingleOutage(status types.ComponentMonitorReportComponentStatus, monitorName string, subComponent *types.SubComponent, now time.Time, logger *logrus.Entry) error {
	activeOutages, err := p.activeMonitorOutages(status.ComponentSlug, status.SubComponentSlug, monitorName, logger)
	if err != nil {
		return err
	}

	if status.Status == types.StatusHealthy {
		if len(activeOutages) == 0 {
			logger.Debug("Sub Component reported healthy, and no active outages to resolve")
			return nil
		}
		if !subComponent.Monitoring.AutoResolve {
			logger.Debug("Auto-resolve disabled, skipping healthy status processing")
			return nil
		}
		for i := range activeOutages {
			p.resolveOutage(&activeOutages[i], now, monitorName, logger)
		}
		return nil
	}

	severity := status.Status.ToSeverity()
	if severity == "" {
		logger.Warn("Invalid status for severity conversion, skipping")
		return nil
	}

	reasons := make([]types.Reason, 0, len(status.Reasons))
	for _, reported := range status.Reasons {
		reason := types.Reason{Type: reported.Type, Check: reported.Check, Results: reported.Results, Links: reported.Links}
		reason.CreatedAt = now.UTC()
		reasons = append(reasons, reason)
	}

	if len(reasons) == 0 {
		logger.Warn("No reasons provided for unhealthy status, skipping")
		return nil
	}

	if len(activeOutages) > 0 {
		active := &activeOutages[0]
		err := p.appendMonitorEvidence(active, reasons, monitorName, logger)
		if err != nil {
			logger.WithFields(logrus.Fields{"outage_id": active.ID, "error": err}).Error("Failed to append evidence to active outage")
		}
		return err
	}

	return p.createOrReopenOutage(status, subComponent, now, severity, defaultMonitorOutageDescription, reasons, nil, monitorName, logger)
}

// processPerReason keeps one active outage per incoming probe reason (Type+Check).
func (p *reportEntryProcessor) processPerReason(status types.ComponentMonitorReportComponentStatus, monitorName string, subComponent *types.SubComponent, now time.Time, logger *logrus.Entry) error {
	activeOutages, err := p.activeMonitorOutages(status.ComponentSlug, status.SubComponentSlug, monitorName, logger)
	if err != nil {
		return err
	}

	if status.Status == types.StatusHealthy {
		if len(activeOutages) == 0 {
			logger.Debug("Sub Component reported healthy, and no active outages to resolve")
			return nil
		}
		if !subComponent.Monitoring.AutoResolve {
			logger.Debug("Auto-resolve disabled, skipping healthy status processing")
			return nil
		}
		for i := range activeOutages {
			p.resolveOutage(&activeOutages[i], now, monitorName, logger)
		}
		return nil
	}

	severity := status.Status.ToSeverity()
	if severity == "" {
		logger.Warn("Invalid status for severity conversion, skipping")
		return nil
	}

	activeByIdentity := make(map[string]*types.Outage, len(activeOutages))
	for i := range activeOutages {
		id, ok := outageReasonIdentity(activeOutages[i])
		if !ok {
			continue
		}
		activeByIdentity[id] = &activeOutages[i]
	}

	incomingIdentities := sets.New[string]()
	for _, reason := range status.Reasons {
		if reason.Check == "" {
			continue
		}
		identity := reasonIdentity(reason)
		incomingIdentities.Insert(identity)

		if existing, ok := activeByIdentity[identity]; ok {
			p.syncOutageDescription(existing, reason.Results, monitorName, logger)
			p.applyReportedLinks(existing.ID, linksFromReasons([]types.Reason{reason}), existing.Links, monitorName, logger)
			continue
		}

		description := monitorOutageDescription(reason.Results)
		if err := p.createOrReopenOutage(status, subComponent, now, severity, description, []types.Reason{reason}, &description, monitorName, logger); err != nil {
			return err
		}
	}

	if !subComponent.Monitoring.AutoResolve {
		return nil
	}

	for identity, existing := range activeByIdentity {
		if incomingIdentities.Has(identity) {
			continue
		}
		p.resolveOutage(existing, now, monitorName, logger)
	}

	return nil
}

func (p *ComponentMonitorReportProcessor) activeMonitorOutages(componentSlug, subComponentSlug, monitorName string, logger *logrus.Entry) ([]types.Outage, error) {
	activeOutages, err := p.outageManager.GetActiveOutagesCreatedBy(componentSlug, subComponentSlug, monitorName)
	if err != nil {
		logger.WithField("error", err).Error("Failed to query active outages")
		return nil, err
	}
	return activeOutages, nil
}

// resolveAbsentReportOutages ends absence outages opened by the absent-report checker for this sub-component.
// Failures are logged rather than returned so service-health processing still runs; the next report retries.
func (p *reportEntryProcessor) resolveAbsentReportOutages(status types.ComponentMonitorReportComponentStatus, monitorName string, subComponent *types.SubComponent, now time.Time, logger *logrus.Entry) {
	if !subComponent.Monitoring.AutoResolve {
		return
	}
	absentOutages, err := p.outageManager.GetActiveOutagesDiscoveredFrom(status.ComponentSlug, status.SubComponentSlug, AbsentReportSource)
	if err != nil {
		p.writeFailed = true
		logger.WithField("error", err).Error("Failed to query active absent-report outages")
		return
	}
	for i := range absentOutages {
		if absentOutages[i].CreatedBy != AbsentReportCreator {
			continue
		}
		p.resolveOutage(&absentOutages[i], now, monitorName, logger.WithField("discovered_from", AbsentReportSource))
	}
}

func (p *reportEntryProcessor) resolveOutage(o *types.Outage, now time.Time, monitorName string, logger *logrus.Entry) {
	o.EndTime = sql.NullTime{Time: now, Valid: true}
	outageLogger := logger.WithField("outage_id", o.ID)
	if err := p.outageManager.UpdateOutage(o, monitorName); err != nil {
		p.writeFailed = true
		outageLogger.WithField("error", err).Error("Failed to resolve outage")
		return
	}
	outageLogger.Info("Successfully auto-resolved outage")
}

func (p *reportEntryProcessor) syncOutageDescription(o *types.Outage, description, monitorName string, logger *logrus.Entry) {
	if description == "" || o.Description == description {
		return
	}
	o.Description = description
	if err := p.outageManager.UpdateOutage(o, monitorName); err != nil {
		p.writeFailed = true
		logger.WithFields(logrus.Fields{"outage_id": o.ID, "error": err}).Error("Failed to update outage description")
	}
}

// createOrReopenOutage reopens a matching outage inside the flap window, otherwise creates one.
// reopenDescription, when non-nil, is written onto a reopened outage.
func (p *reportEntryProcessor) createOrReopenOutage(
	status types.ComponentMonitorReportComponentStatus,
	subComponent *types.SubComponent,
	now time.Time,
	severity types.Severity,
	description string,
	reasons []types.Reason,
	reopenDescription *string,
	monitorName string,
	logger *logrus.Entry,
) error {
	recent, err := p.outageManager.FindReopenableOutage(status.ComponentSlug, status.SubComponentSlug, monitorName, now.Add(-flapWindow), reasons)
	if err != nil {
		logger.WithField("error", err).Error("Failed to query recently-closed outages")
		return err
	}
	if recent != nil {
		p.reopenOutage(recent, severity, reopenDescription, reasons, monitorName, logger)
		return nil
	}
	return p.createMonitorOutage(status, subComponent, now, severity, description, reasons, monitorName, logger)
}

func (p *reportEntryProcessor) reopenOutage(o *types.Outage, severity types.Severity, description *string, incoming []types.Reason, monitorName string, logger *logrus.Entry) {
	o.EndTime = sql.NullTime{Valid: false}
	o.Severity = severity
	if description != nil {
		o.Description = *description
	}
	outageLogger := logger.WithField("outage_id", o.ID)
	if err := p.outageManager.UpdateOutage(o, monitorName); err != nil {
		p.writeFailed = true
		outageLogger.WithField("error", err).Error("Failed to reopen outage")
		return
	}
	if err := p.appendMonitorEvidence(o, incoming, monitorName, logger); err != nil {
		p.writeFailed = true
		outageLogger.WithField("error", err).Error("Failed to append evidence to reopened outage")
	}
	outageLogger.Info("Reopened recently-closed outage due to recurring probe failure")
}

func (p *reportEntryProcessor) createMonitorOutage(
	status types.ComponentMonitorReportComponentStatus,
	subComponent *types.SubComponent,
	now time.Time,
	severity types.Severity,
	description string,
	reasons []types.Reason,
	monitorName string,
	logger *logrus.Entry,
) error {
	outage := types.Outage{
		ComponentName:    status.ComponentSlug,
		SubComponentName: status.SubComponentSlug,
		Severity:         severity,
		StartTime:        now,
		EndTime:          sql.NullTime{Valid: false},
		Description:      description,
		DiscoveredFrom:   ComponentMonitor,
		CreatedBy:        monitorName,
	}
	if !subComponent.RequiresConfirmation {
		outage.ConfirmedAt = sql.NullTime{Time: now, Valid: true}
	}
	if message, valid := outage.Validate(); !valid {
		return fmt.Errorf("validation failed: %s", message)
	}
	distinct := types.NewReasons(nil, reasons)
	if err := p.outageManager.CreateOutage(&outage, distinct, monitorName, ""); err != nil {
		p.writeFailed = true
		logger.WithField("error", err).Error("Failed to create outage")
		return nil
	}
	p.applyReportedLinks(outage.ID, linksFromReasons(reasons), nil, monitorName, logger)
	logger.WithFields(logrus.Fields{
		"outage_id":    outage.ID,
		"reason_count": len(distinct),
	}).Info("Successfully created outage with reasons")
	return nil
}

func reasonIdentity(r types.Reason) string {
	return string(r.Type) + "\x00" + r.Check
}

func outageReasonIdentity(o types.Outage) (string, bool) {
	if len(o.Reasons) == 0 {
		return "", false
	}
	return reasonIdentity(o.Reasons[0]), true
}

func linksFromReasons(reasons []types.Reason) []types.ReportedLink {
	var links []types.ReportedLink
	for _, reason := range reasons {
		links = append(links, reason.Links...)
	}
	return links
}

func (p *ComponentMonitorReportProcessor) appendMonitorEvidence(active *types.Outage, reasons []types.Reason, monitorName string, logger *logrus.Entry) error {
	added := types.NewReasons(active.Reasons, reasons)
	links := newReportedLinks(active.ID, linksFromReasons(reasons), active.Links, logger)
	if len(added) == 0 && len(links) == 0 {
		return nil
	}
	if err := p.outageManager.AppendOutageEvidence(active.ID, added, links, monitorName); err != nil {
		return fmt.Errorf("%w to outage %d: %w", errMonitorEvidenceAppend, active.ID, err)
	}
	return nil
}

func newReportedLinks(outageID uint, reported []types.ReportedLink, existing []types.OutageLink, logger *logrus.Entry) []types.OutageLink {
	seen := sets.New[string]()
	for _, link := range existing {
		if link.URL != "" {
			seen.Insert(link.URL)
		}
	}
	var links []types.OutageLink
	for _, link := range reported {
		rawURL, linkType, ok := link.Normalize()
		if !ok {
			logger.WithField("url", link.URL).Warn("Skipping invalid reported link")
			continue
		}
		if seen.Has(rawURL) {
			continue
		}
		seen.Insert(rawURL)
		links = append(links, types.OutageLink{
			OutageID: outageID,
			URL:      rawURL,
			LinkType: linkType,
		})
	}
	return links
}

func (p *reportEntryProcessor) applyReportedLinks(outageID uint, reported []types.ReportedLink, existing []types.OutageLink, monitorName string, logger *logrus.Entry) {
	for _, link := range newReportedLinks(outageID, reported, existing, logger) {
		if err := p.outageManager.AddOutageLink(&link, monitorName); err != nil {
			p.writeFailed = true
			logger.WithFields(logrus.Fields{
				"outage_id": outageID,
				"url":       link.URL,
				"error":     err,
			}).Error("Failed to add reported link")
		}
	}
}
