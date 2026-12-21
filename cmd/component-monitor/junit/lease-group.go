package junit

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"ship-status-dash/cmd/component-monitor/internal/probehttp"
	"ship-status-dash/pkg/types"

	"github.com/sirupsen/logrus"
)

const (
	maxBuildLogScanBytes  = 8 * 1024 * 1024
	maxBuildLogTokenBytes = 1024 * 1024
)

// leaseLinePattern matches ci-tools leaseStep.acquireLeases. The line is not anchored:
// live logs wrap it in ANSI color and a logrus prefix.
var leaseLinePattern = regexp.MustCompile(`Acquired \d+ lease\(s\) for [^:]+: \[([^\]]*)\]`)

type leaseCacheEntry struct {
	account string
	ok      bool
}

// probeByGroup pools runs that share a leased cloud account. Reason.Check is the account id.
func (p *JUnitProber) probeByGroup(ctx context.Context) ProbeResult {
	grouped := map[string][]junitRunEval{}
	var staleReasons []types.Reason
	var readErr error
	for _, job := range p.jobNames {
		builds, stale, err := p.jobBuilds(ctx, job)
		if err != nil {
			logrus.WithError(err).WithFields(logrus.Fields{
				"component":     p.componentSlug,
				"sub_component": p.subComponentSlug,
				"job":           job,
			}).Warn("skipping unreadable junit job")
			if readErr == nil {
				readErr = err
			}
			continue
		}
		if stale != nil {
			staleReasons = append(staleReasons, stale.Reasons...)
			continue
		}
		counts := junitSelectionCounts{considered: len(builds)}
		var jobReadErr error
		for _, buildID := range builds {
			run, included, perr := p.evaluateIncludedBuild(ctx, job, buildID)
			if perr != nil {
				logrus.WithError(perr).WithFields(logrus.Fields{"job": job, "build": buildID}).Warn("skipping junit build")
				counts.readErrors++
				if jobReadErr == nil {
					jobReadErr = perr
				}
				continue
			}
			switch included {
			case includeUnscored:
				counts.unscored++
				continue
			case includeDroppedAge:
				counts.olderThanMaxAge++
				continue
			}
			key, keyOK, keyErr := p.leaseResourcePrefix(ctx, job, buildID)
			if keyErr != nil {
				logrus.WithError(keyErr).WithFields(logrus.Fields{"job": job, "build": buildID}).Warn("skipping junit build")
				counts.readErrors++
				if jobReadErr == nil {
					jobReadErr = keyErr
				}
				continue
			}
			if !keyOK {
				counts.skippedNoLease++
				continue
			}
			counts.scored++
			grouped[key] = append(grouped[key], run)
		}
		counts.withinMaxAge = counts.scored + counts.unscored + counts.skippedNoLease
		p.logMaxAgeSelection(job, counts)
		if counts.scored == 0 && jobReadErr != nil && readErr == nil {
			readErr = jobReadErr
		}
		if counts.scored == 0 && counts.unscored > 0 && readErr == nil {
			readErr = fmt.Errorf("no junit runs scored for %s on job %s", p.settings.ArtifactPath, job)
		}
	}

	var reasons []types.Reason
	reasons = append(reasons, staleReasons...)
	keys := make([]string, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		reason, unhealthy := p.consecutiveStreakReason(key, grouped[key])
		if unhealthy {
			reasons = append(reasons, reason)
		}
	}
	return p.combineJobProbe(p.severity.ToStatus(), reasons, readErr)
}

func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (p *JUnitProber) consecutiveStreakReason(check string, runs []junitRunEval) (types.Reason, bool) {
	threshold := p.settings.FailedRunsThreshold
	if threshold < 1 {
		threshold = 1
	}
	if p.settings.LatestRunGroupWindow > 0 {
		return p.latestGroupFailureReason(check, runs, threshold)
	}
	sortRunsNewestFirst(runs)
	var streak []junitRunEval
	for _, run := range runs {
		if !junitEvalUnhealthy(run.total, run.failed, run.artifactSig) {
			break
		}
		streak = append(streak, run)
	}
	if len(streak) < threshold {
		return types.Reason{}, false
	}
	return p.leaseFailureReason(check, streak, fmt.Sprintf("%d consecutive failure(s) (threshold %d).", len(streak), threshold)), true
}

func (p *JUnitProber) latestGroupFailureReason(check string, runs []junitRunEval, threshold int) (types.Reason, bool) {
	cohort := runsInLatestGroup(runs, p.settings.LatestRunGroupWindow)
	p.logLatestWindowSelection("", check, len(runs), len(cohort))
	var failed []junitRunEval
	for _, run := range cohort {
		if junitEvalUnhealthy(run.total, run.failed, run.artifactSig) {
			failed = append(failed, run)
		}
	}
	if len(failed) < threshold {
		return types.Reason{}, false
	}
	return p.leaseFailureReason(check, failed, fmt.Sprintf(
		"%d failure(s) in the latest %s (threshold %d).",
		len(failed), shortDuration(p.settings.LatestRunGroupWindow), threshold,
	)), true
}

func (p *JUnitProber) leaseFailureReason(check string, runs []junitRunEval, summary string) types.Reason {
	summaries := make([]string, 0, len(runs))
	for _, run := range runs {
		summaries = append(summaries, p.runSummary(run, run.job+"/"+run.buildID))
	}
	return types.Reason{
		Type:    types.CheckTypeJUnit,
		Check:   check,
		Results: junitDescription("Cloud account: "+check, summary) + "\n\n**Failed runs:**\n\n" + strings.Join(summaries, "\n"),
	}
}

func (p *JUnitProber) leaseResourcePrefix(ctx context.Context, job, buildID string) (string, bool, error) {
	if account, ok, hit := p.loadLeaseCache(job, buildID); hit {
		return account, ok, nil
	}
	account, matched, err := p.readLeaseAccount(ctx, job, buildID)
	if err != nil {
		if isHTTP404(err) {
			p.storeLeaseCache(job, buildID, "", false)
			return "", false, nil
		}
		return "", false, err
	}
	if !matched || account == "" {
		p.storeLeaseCache(job, buildID, "", false)
		return "", false, nil
	}
	p.storeLeaseCache(job, buildID, account, true)
	return account, true, nil
}

func (p *JUnitProber) loadLeaseCache(job, buildID string) (string, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.leaseCache[junitEvalCacheKey(job, buildID)]
	if !ok {
		return "", false, false
	}
	return entry.account, entry.ok, true
}

func (p *JUnitProber) storeLeaseCache(job, buildID, account string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.leaseCache[junitEvalCacheKey(job, buildID)] = leaseCacheEntry{account: account, ok: ok}
}

// readLeaseAccount streams build-log.txt until the first lease line or 8 MiB.
// Prow stores the object with gzip content-encoding, so this does not send a Range header.
func (p *JUnitProber) readLeaseAccount(ctx context.Context, job, buildID string) (string, bool, error) {
	u := p.prowLogObjectURL(job, buildID, prowObjectBuildLog)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", false, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return "", false, &probehttp.TransportError{Cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", false, &probehttp.StatusError{Code: resp.StatusCode, Resource: u}
	}
	reader, closeReader, err := decompressedLogReader(resp.Body)
	if err != nil {
		return "", false, err
	}
	defer closeReader()

	limited := io.LimitReader(reader, maxBuildLogScanBytes)
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 64*1024), maxBuildLogTokenBytes)
	for scanner.Scan() {
		account, matched := accountFromLeaseLine(scanner.Text())
		if matched {
			return account, true, nil
		}
	}
	if err := scanner.Err(); err != nil && err != bufio.ErrTooLong {
		return "", false, err
	}
	return "", false, nil
}

func accountFromResourceName(name string) (string, bool) {
	parts := strings.Split(name, "--")
	if len(parts) < 3 || parts[0] == "" {
		return "", false
	}
	return parts[0], true
}

func accountFromLeaseLine(line string) (string, bool) {
	match := leaseLinePattern.FindStringSubmatch(line)
	if match == nil {
		return "", false
	}
	for _, name := range strings.Fields(match[1]) {
		if account, ok := accountFromResourceName(name); ok {
			return account, true
		}
	}
	return "", true
}

func decompressedLogReader(body io.Reader) (io.Reader, func(), error) {
	buffered := bufio.NewReader(body)
	magic, err := buffered.Peek(2)
	if err != nil && err != io.EOF {
		return nil, func() {}, err
	}
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, func() {}, err
		}
		return gz, func() { _ = gz.Close() }, nil
	}
	return buffered, func() {}, nil
}
