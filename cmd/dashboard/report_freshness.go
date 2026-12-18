package main

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"ship-status-dash/pkg/types"
)

const (
	reportCacheInterval time.Duration = 30 * time.Second
	reportCacheTimeout  time.Duration = 5 * time.Second
	reportCacheMaxAge   time.Duration = 3 * reportCacheInterval
)

type reportSnapshot struct {
	loadedAt time.Time
	pings    map[types.SubComponentRef]time.Time
}

type reportFreshness struct {
	config   func() *types.DashboardConfig
	load     func(context.Context) ([]types.ComponentReportPing, error)
	snapshot atomic.Pointer[reportSnapshot]
	last     *prometheus.Desc
	cadence  *prometheus.Desc
	ready    *prometheus.Desc
}

func newReportFreshness(config func() *types.DashboardConfig, load func(context.Context) ([]types.ComponentReportPing, error)) *reportFreshness {
	labels := []string{"component", "sub_component"}
	return &reportFreshness{
		config: config, load: load,
		last:    prometheus.NewDesc(prometheus.BuildFQName(dashboardMetricsNamespace, "report", "last_persisted_timestamp_seconds"), "Unix timestamp of the last fully persisted report, or zero if never persisted.", labels, nil),
		cadence: prometheus.NewDesc(prometheus.BuildFQName(dashboardMetricsNamespace, "report", "expected_interval_seconds"), "Configured report cadence in seconds.", labels, nil),
		ready:   prometheus.NewDesc(prometheus.BuildFQName(dashboardMetricsNamespace, "report", "cache_available"), "Whether this replica has a usable report cache snapshot (1 or 0).", nil, nil),
	}
}

func (f *reportFreshness) refresh(ctx context.Context) error {
	queryCtx, cancel := context.WithTimeout(ctx, reportCacheTimeout)
	defer cancel()
	rows, err := f.load(queryCtx)
	if err != nil {
		return err
	}
	pings := make(map[types.SubComponentRef]time.Time, len(rows))
	for _, row := range rows {
		if row.PersistedAt != nil {
			pings[types.SubComponentRef{ComponentSlug: row.ComponentName, SubSlug: row.SubComponentName}] = *row.PersistedAt
		}
	}
	f.snapshot.Store(&reportSnapshot{loadedAt: time.Now(), pings: pings})
	return nil
}

func (f *reportFreshness) run(ctx context.Context, log *logrus.Logger) {
	ticker := time.NewTicker(reportCacheInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := f.refresh(ctx); err != nil && ctx.Err() == nil {
			log.WithError(err).Warn("Failed to refresh report freshness cache")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (f *reportFreshness) Describe(ch chan<- *prometheus.Desc) {
	ch <- f.last
	ch <- f.cadence
	ch <- f.ready
}

func (f *reportFreshness) Collect(ch chan<- prometheus.Metric) {
	snapshot := f.snapshot.Load()
	available := snapshot != nil && time.Since(snapshot.loadedAt) <= reportCacheMaxAge
	ready := 0.0
	if available {
		ready = 1
	}
	ch <- prometheus.MustNewConstMetric(f.ready, prometheus.GaugeValue, ready)
	for _, component := range f.config().Components {
		for _, sub := range component.Subcomponents {
			if sub.Monitoring == nil || sub.Monitoring.ComponentMonitor == "" {
				continue
			}
			interval, err := time.ParseDuration(sub.Monitoring.Frequency)
			if err != nil || interval <= 0 {
				continue
			}
			ch <- prometheus.MustNewConstMetric(f.cadence, prometheus.GaugeValue, interval.Seconds(), component.Slug, sub.Slug)
			if available {
				timestamp := 0.0
				if ping := snapshot.pings[types.SubComponentRef{ComponentSlug: component.Slug, SubSlug: sub.Slug}]; !ping.IsZero() {
					timestamp = float64(ping.UnixNano()) / float64(time.Second)
				}
				ch <- prometheus.MustNewConstMetric(f.last, prometheus.GaugeValue, timestamp, component.Slug, sub.Slug)
			}
		}
	}
}
