package main

import (
	"context"
	"sort"
	"sync"
	"time"

	"ship-status-dash/pkg/types"

	"github.com/sirupsen/logrus"
)

// Prober is an interface for component probes.
type Prober interface {
	Probe(ctx context.Context, results chan<- ProbeResult)
}

type reportSender interface {
	SendReport(results []types.ComponentMonitorReportComponentStatus) error
	PrintReport(results []types.ComponentMonitorReportComponentStatus) error
}

const (
	ProbeTypeHTTP       = "http"
	ProbeTypeJUnit      = "junit"
	ProbeTypePrometheus = "prometheus"
	ProbeTypeSystemd    = "systemd"
	ProbeTypeJira       = "jira"

	// massFailureThreshold is the fraction of probes that must be unhealthy or
	// errored in a single cycle to trigger mass failure suppression. When exceeded,
	// the report is withheld for a grace period to avoid false-positive outage
	// cascades from transient monitoring infrastructure failures.
	massFailureThreshold = 0.5

	// maxMassFailureGraceCycles is the number of consecutive mass failure cycles
	// during which reports are suppressed. After this many cycles, the orchestrator
	// resumes sending reports so that genuine outages are not hidden indefinitely.
	maxMassFailureGraceCycles = 3

	// minProbesForMassFailure is the minimum number of probe results required
	// before mass failure detection activates. Small probe sets are excluded
	// because a single unhealthy component would exceed the threshold.
	minProbesForMassFailure = 3
)

type ProbeResult struct {
	types.ComponentMonitorReportComponentStatus
	ProbeType string
	Error     error
}

type scheduledProber struct {
	prober    Prober
	frequency time.Duration

	mu     sync.Mutex
	lastOK time.Time
}

func (s *scheduledProber) due(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastOK.IsZero() || now.Sub(s.lastOK) >= s.frequency
}

func (s *scheduledProber) recordSuccess(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastOK = at
}

// ProbeOrchestrator manages the execution of component probes.
type ProbeOrchestrator struct {
	schedule     []scheduledProber
	frequency    time.Duration
	reportClient reportSender
	log          *logrus.Logger

	consecutiveMassFailures int
}

// probeOutcome carries a probe result with the schedule entry that produced it.
type probeOutcome struct {
	result     ProbeResult
	scheduled  *scheduledProber
	cycleStart time.Time
}

// NewProbeOrchestrator creates a new ProbeOrchestrator.
func NewProbeOrchestrator(schedule []scheduledProber, frequency time.Duration, dashboardURL string, componentMonitorName string, authToken string, log *logrus.Logger) *ProbeOrchestrator {
	return &ProbeOrchestrator{
		schedule:     schedule,
		frequency:    frequency,
		reportClient: NewReportClient(dashboardURL, componentMonitorName, authToken),
		log:          log,
	}
}

func scheduleAtFrequency(probers []Prober, frequency time.Duration) []scheduledProber {
	schedule := make([]scheduledProber, len(probers))
	for i, p := range probers {
		schedule[i] = scheduledProber{prober: p, frequency: frequency}
	}
	return schedule
}

// Run starts the probe orchestration loop.
func (o *ProbeOrchestrator) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			o.log.Warn("Context canceled, exiting")
			return
		}

		startTime := time.Now()
		o.runOnce(ctx)
		elapsed := time.Since(startTime)
		o.log.Infof("Probing completed in %s", elapsed)
		if !o.waitForNextCycle(ctx, elapsed) {
			return
		}
	}
}

func (o *ProbeOrchestrator) runOnce(ctx context.Context) {
	cycleStart := time.Now()
	due := o.dueProbers(cycleStart)
	if len(due) == 0 {
		o.log.Info("No probes due this cycle")
		return
	}

	outcomes := o.startProbes(ctx, due, cycleStart)
	results := o.collectProbeResults(ctx, outcomes, len(due))

	if o.isMassFailure(results) {
		return
	}

	mergedResults := mergeStatuses(results)
	if len(mergedResults) == 0 {
		o.log.Info("No statuses to report this cycle")
		return
	}
	if err := o.reportClient.SendReport(mergedResults); err != nil {
		o.log.Errorf("Error sending report: %v", err)
	} else {
		o.log.Infof("Report sent successfully")
	}
}

// isMassFailure detects when a large fraction of probes fail simultaneously,
// which strongly indicates a monitoring infrastructure issue (e.g., Prometheus/Thanos
// unreachable) rather than genuine component failures. Returns true to suppress the
// report for the current cycle. After maxMassFailureGraceCycles consecutive
// suppressions, reports resume so genuine outages are not hidden.
func (o *ProbeOrchestrator) isMassFailure(results []ProbeResult) bool {
	// Exclude errored probes: they indicate probe-level issues (e.g. invalid
	// query syntax) and are already omitted by mergeStatuses via the
	// absent-report-checker path. Only non-errored unhealthy results signal a
	// potential monitoring infrastructure outage.
	var nonErrored, unhealthy int
	for _, r := range results {
		if r.Error != nil {
			continue
		}
		nonErrored++
		if r.Status != types.StatusHealthy {
			unhealthy++
		}
	}

	if nonErrored < minProbesForMassFailure {
		return false
	}

	ratio := float64(unhealthy) / float64(nonErrored)
	if ratio <= massFailureThreshold {
		if o.consecutiveMassFailures > 0 {
			o.log.Infof("Mass failure condition cleared after %d suppressed cycles", o.consecutiveMassFailures)
		}
		o.consecutiveMassFailures = 0
		return false
	}

	o.consecutiveMassFailures++
	if o.consecutiveMassFailures <= maxMassFailureGraceCycles {
		o.log.Warnf("Suspected monitoring infrastructure failure: %d/%d non-errored probes unhealthy (%.0f%%), suppressing report (grace cycle %d/%d)",
			unhealthy, nonErrored, ratio*100, o.consecutiveMassFailures, maxMassFailureGraceCycles)
		return true
	}

	o.log.Warnf("Mass failure persisted beyond grace period (%d cycles), reporting %d/%d non-errored probes as unhealthy",
		o.consecutiveMassFailures, unhealthy, nonErrored)
	return false
}

// DryRun runs probes once and outputs the report as JSON to stdout.
func (o *ProbeOrchestrator) DryRun(ctx context.Context) {
	due := make([]*scheduledProber, len(o.schedule))
	for i := range o.schedule {
		due[i] = &o.schedule[i]
	}
	outcomes := o.startProbes(ctx, due, time.Now())
	results := o.collectProbeResults(ctx, outcomes, len(due))
	mergedResults := mergeStatuses(results)
	if err := o.reportClient.PrintReport(mergedResults); err != nil {
		o.log.Errorf("Error outputting report: %v", err)
	}
}

func (o *ProbeOrchestrator) dueProbers(now time.Time) []*scheduledProber {
	var due []*scheduledProber
	for i := range o.schedule {
		s := &o.schedule[i]
		if s.due(now) {
			due = append(due, s)
		}
	}
	return due
}

func (o *ProbeOrchestrator) startProbes(ctx context.Context, due []*scheduledProber, cycleStart time.Time) <-chan probeOutcome {
	outcomes := make(chan probeOutcome, len(due))
	o.log.Infof("Probing %d of %d components...", len(due), len(o.schedule))
	for _, s := range due {
		s := s
		go func() {
			ch := make(chan ProbeResult, 1)
			s.prober.Probe(ctx, ch)
			var r ProbeResult
			select {
			case r = <-ch:
			case <-ctx.Done():
				return
			}
			select {
			case outcomes <- probeOutcome{result: r, scheduled: s, cycleStart: cycleStart}:
			case <-ctx.Done():
			}
		}()
	}
	return outcomes
}

func (o *ProbeOrchestrator) collectProbeResults(ctx context.Context, outcomes <-chan probeOutcome, expected int) []ProbeResult {
	probesCompleted := 0
	results := []ProbeResult{}
	if expected == 0 {
		return results
	}
	timeout := time.After(o.frequency)

	for probesCompleted < expected {
		select {
		case outcome := <-outcomes:
			probeResult := outcome.result
			resultLog := o.log.WithFields(logrus.Fields{
				"component":     probeResult.ComponentSlug,
				"sub_component": probeResult.SubComponentSlug,
				"status":        probeResult.Status,
				"probe_type":    probeResult.ProbeType,
			})
			if probeResult.Error != nil {
				resultLog.Errorf("Error: %v", probeResult.Error)
			} else {
				resultLog.Info("Component monitor probe result received")
				if outcome.scheduled != nil {
					outcome.scheduled.recordSuccess(outcome.cycleStart)
				}
			}
			results = append(results, probeResult)
			probesCompleted++
		case <-ctx.Done():
			o.log.Warn("Context canceled during probe collection, exiting")
			return results
		case <-timeout:
			o.log.Warnf("Timeout waiting for probe results after %s, restarting probe cycle", o.frequency)
			return results
		}
	}

	return results
}

func (o *ProbeOrchestrator) waitForNextCycle(ctx context.Context, elapsed time.Duration) bool {
	if elapsed < o.frequency {
		sleepDuration := o.frequency - elapsed
		o.log.Infof("Will probe again in %s", sleepDuration)
		select {
		case <-ctx.Done():
			o.log.Warn("Context canceled during sleep, exiting")
			return false
		case <-time.After(sleepDuration):
		}
	}
	return true
}

// mergeStatuses merges multiple status reports for the same component/sub-component
// into a single unified status. It groups by (ComponentSlug, SubComponentSlug), combines all
// reasons from unhealthy probes (merging reasons that share Type and Check), and determines the most critical status when multiple probes report different statuses.
// If there are any errored statuses and all non-errored statuses are Healthy, the component/sub-component
// is omitted from the report. Otherwise an errored status marks the merged status Incomplete.
func mergeStatuses(probeResults []ProbeResult) []types.ComponentMonitorReportComponentStatus {
	if len(probeResults) == 0 {
		return []types.ComponentMonitorReportComponentStatus{}
	}

	type componentKey struct {
		component    string
		subComponent string
	}

	grouped := make(map[componentKey][]ProbeResult)
	for _, probeResult := range probeResults {
		key := componentKey{
			component:    probeResult.ComponentSlug,
			subComponent: probeResult.SubComponentSlug,
		}
		grouped[key] = append(grouped[key], probeResult)
	}

	merged := make([]types.ComponentMonitorReportComponentStatus, 0, len(grouped))
	for key, group := range grouped {
		if result := mergeStatusesForSubComponent(key.component, key.subComponent, group); result != nil {
			merged = append(merged, *result)
		}
	}

	// Sort results for deterministic output
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].ComponentSlug != merged[j].ComponentSlug {
			return merged[i].ComponentSlug < merged[j].ComponentSlug
		}
		return merged[i].SubComponentSlug < merged[j].SubComponentSlug
	})

	return merged
}

// mergeStatusesForSubComponent merges probe results for a single component/sub-component.
// Returns nil if the component/sub-component should be omitted from the report.
func mergeStatusesForSubComponent(componentSlug, subComponentSlug string, group []ProbeResult) *types.ComponentMonitorReportComponentStatus {
	hasError := false
	var nonErroredStatuses []types.ComponentMonitorReportComponentStatus

	for _, probeResult := range group {
		if probeResult.Error != nil {
			hasError = true
		} else {
			nonErroredStatuses = append(nonErroredStatuses, probeResult.ComponentMonitorReportComponentStatus)
		}
	}

	if hasError {
		allHealthy := true
		for _, status := range nonErroredStatuses {
			if status.Status != types.StatusHealthy {
				allHealthy = false
				break
			}
		}
		// If we have an error in a probe, and the sub-component would otherwise be healthy, we omit the status from the report so that the absent-report-checker can create an outage if it continues to error.
		// This allows an admin to look into the error with the probe.
		if allHealthy {
			return nil
		}
	}

	if len(nonErroredStatuses) == 0 {
		return nil
	}

	var allFailedReasons []types.Reason
	mostCriticalStatus := types.StatusHealthy

	for _, status := range nonErroredStatuses {
		if status.Status != types.StatusHealthy {
			allFailedReasons = append(allFailedReasons, status.Reasons...)
		}
		currentLevel := types.GetSeverityLevel(status.Status.ToSeverity())
		mostCriticalLevel := types.GetSeverityLevel(mostCriticalStatus.ToSeverity())
		if currentLevel > mostCriticalLevel {
			mostCriticalStatus = status.Status
		}
	}

	// The dashboard keys an outage on Type+Check, so reasons sharing that identity are reported once.
	// An errored probe may own a still-failing reason, so the report is marked incomplete and the
	// dashboard does not resolve outages missing from it.
	result := &types.ComponentMonitorReportComponentStatus{
		ComponentSlug:    componentSlug,
		SubComponentSlug: subComponentSlug,
		Status:           mostCriticalStatus,
		Reasons:          types.MergeReasonsByIdentity(allFailedReasons),
		Incomplete:       hasError,
	}
	if mostCriticalStatus == types.StatusHealthy {
		result.Reasons = nil
	}
	return result
}
