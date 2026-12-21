package main

import (
	"context"
	"errors"
	"net"
	"sort"
	"sync"
	"time"

	"ship-status-dash/cmd/component-monitor/internal/probehttp"
	"ship-status-dash/pkg/types"

	"github.com/sirupsen/logrus"
	"k8s.io/apimachinery/pkg/util/sets"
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
	probeType string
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
	metrics      *monitorMetrics

	consecutiveMassFailures int
}

// probeOutcome carries a probe result with the schedule entry that produced it.
type probeOutcome struct {
	result    ProbeResult
	scheduled *scheduledProber
	elapsed   time.Duration
}

// NewProbeOrchestrator creates a new ProbeOrchestrator.
func NewProbeOrchestrator(schedule []scheduledProber, frequency time.Duration, reportClient reportSender, log *logrus.Logger, metrics *monitorMetrics) *ProbeOrchestrator {
	return &ProbeOrchestrator{
		schedule:     schedule,
		frequency:    frequency,
		reportClient: reportClient,
		log:          log,
		metrics:      metrics,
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
	cycleOutcome := cycleNoDueProbes
	if o.metrics != nil {
		defer func() {
			o.metrics.cycles.WithLabelValues(cycleOutcome).Inc()
			o.metrics.cycleDuration.WithLabelValues(cycleOutcome).Observe(time.Since(cycleStart).Seconds())
			o.metrics.lastCompletion.SetToCurrentTime()
		}()
	}
	due := o.dueProbers(cycleStart)
	if len(due) == 0 {
		o.log.Info("No probes due this cycle")
		return
	}

	results := o.runProbes(ctx, due, cycleStart)
	if ctx.Err() != nil {
		cycleOutcome = cycleCanceled
		return
	}

	if o.isMassFailure(results) {
		cycleOutcome = cycleSuppressed
		return
	}

	mergedResults := mergeStatuses(results)
	if len(mergedResults) == 0 {
		cycleOutcome = cycleNoStatuses
		o.log.Info("No statuses to report this cycle")
		return
	}
	if err := o.reportClient.SendReport(mergedResults); err != nil {
		cycleOutcome = cycleDeliveryFailed
		o.log.Errorf("Error sending report: %v", err)
	} else {
		cycleOutcome = cycleDelivered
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
	results := o.runProbes(ctx, due, time.Now())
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

func (o *ProbeOrchestrator) runProbes(ctx context.Context, due []*scheduledProber, cycleStart time.Time) []ProbeResult {
	probeCtx, cancel := context.WithDeadline(ctx, cycleStart.Add(o.frequency))
	defer cancel()
	return o.collectProbeResults(probeCtx, o.startProbes(probeCtx, due), due, cycleStart)
}

func (o *ProbeOrchestrator) startProbes(ctx context.Context, due []*scheduledProber) <-chan probeOutcome {
	outcomes := make(chan probeOutcome, len(due))
	o.log.Infof("Probing %d of %d components...", len(due), len(o.schedule))
	for _, scheduled := range due {
		go func() {
			start := time.Now()
			ch := make(chan ProbeResult, 1)
			scheduled.prober.Probe(ctx, ch)
			if ctx.Err() != nil {
				return
			}
			result := ProbeResult{ProbeType: scheduled.probeType, Error: errors.New("probe returned no result")}
			select {
			case result = <-ch:
			default:
			}
			outcomes <- probeOutcome{result: result, scheduled: scheduled, elapsed: time.Since(start)}
		}()
	}
	return outcomes
}

func (o *ProbeOrchestrator) collectProbeResults(ctx context.Context, outcomes <-chan probeOutcome, due []*scheduledProber, cycleStart time.Time) []ProbeResult {
	results := []ProbeResult{}
	pending := sets.New(due...)
	consume := func(outcome probeOutcome) {
		pending.Delete(outcome.scheduled)
		result := outcome.result
		resultLog := o.log.WithFields(logrus.Fields{
			"component": result.ComponentSlug, "sub_component": result.SubComponentSlug,
			"status": result.Status, "probe_type": result.ProbeType,
		})
		if result.Error != nil {
			resultLog.Errorf("Error: %v", result.Error)
		} else {
			resultLog.Info("Component monitor probe result received")
			outcome.scheduled.recordSuccess(cycleStart)
		}
		o.metrics.observeProbe(outcome.scheduled.probeType, classifyProbe(result), outcome.elapsed)
		results = append(results, result)
	}
	for len(pending) > 0 {
		select {
		case outcome := <-outcomes:
			consume(outcome)
		case <-ctx.Done():
			outcome := outcomeCanceled
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				outcome = outcomeTimeout
				if o.metrics != nil {
					o.metrics.collectionTimeouts.Inc()
				}
			}
			o.log.WithError(ctx.Err()).Warn("Probe collection ended before all results were received")
			for len(pending) > 0 {
				select {
				case result := <-outcomes:
					consume(result)
				default:
					for scheduled := range pending {
						o.metrics.observeProbe(scheduled.probeType, outcome, time.Since(cycleStart))
					}
					return results
				}
			}
			return results
		}
	}

	return results
}

func classifyProbe(result ProbeResult) string {
	if result.Error == nil {
		if result.Status == types.StatusHealthy {
			return outcomeHealthy
		}
		return outcomeUnhealthy
	}
	var timeout net.Error
	var transportErr *probehttp.TransportError
	var statusErr *probehttp.StatusError
	switch {
	case errors.Is(result.Error, context.Canceled):
		return outcomeCanceled
	case errors.Is(result.Error, context.DeadlineExceeded), errors.As(result.Error, &timeout) && timeout.Timeout():
		return outcomeTimeout
	case errors.As(result.Error, &statusErr):
		return outcomeHTTPRejected
	case errors.As(result.Error, &transportErr):
		return outcomeTransportError
	default:
		return outcomeExecutionError
	}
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
// reasons from unhealthy probes, and determines the most critical status when multiple probes report different statuses.
// If there are any errored statuses and all non-errored statuses are Healthy, the component/sub-component
// is omitted from the report.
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

	result := &types.ComponentMonitorReportComponentStatus{
		ComponentSlug:    componentSlug,
		SubComponentSlug: subComponentSlug,
		Status:           mostCriticalStatus,
		Reasons:          allFailedReasons,
	}
	if mostCriticalStatus == types.StatusHealthy {
		result.Reasons = nil
	}
	return result
}
