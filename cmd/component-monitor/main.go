package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	promclientv1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
	apimachineryerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"

	"ship-status-dash/cmd/component-monitor/junit"
	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/telemetry"
	"ship-status-dash/pkg/types"
	"ship-status-dash/pkg/utils"
)

// Options contains command-line configuration options for the component monitor.
type Options struct {
	ConfigPath   string
	DashboardURL string
	Name         string
	// KubeconfigDir is the path to a directory containing kubeconfig files for different clusters.
	// Each file should be named after the cluster with a ".config" suffix (e.g., "app.ci.config" for the app.ci cluster).
	// When this is set, prometheusLocation in the config must be a cluster name, not a URL.
	KubeconfigDir            string
	ReportAuthTokenFile      string
	DryRun                   bool
	ValidateOnly             bool
	ConfigUpdatePollInterval time.Duration
	HealthPort               int
	MetricsListenAddress     string
	LogLevel                 string
}

// NewOptions parses command-line flags and returns a new Options instance.
func NewOptions() *Options {
	opts := &Options{}

	flag.StringVar(&opts.ConfigPath, "config-path", "", "Path to component monitor config file")
	flag.StringVar(&opts.DashboardURL, "dashboard-url", "", "Dashboard API base URL")
	flag.StringVar(&opts.Name, "name", "", "Name of the component monitor")
	flag.StringVar(&opts.KubeconfigDir, "kubeconfig-dir", "", "Path to directory containing kubeconfig files for different clusters (each file named after the cluster)")
	flag.StringVar(&opts.ReportAuthTokenFile, "report-auth-token-file", "", "Path to file containing bearer token for authenticating report requests")
	flag.BoolVar(&opts.DryRun, "dry-run", false, "Run probes once and output JSON report instead of sending to dashboard")
	flag.BoolVar(&opts.ValidateOnly, "validate-only", false, "Validate config and exit without starting the monitor")
	flag.DurationVar(&opts.ConfigUpdatePollInterval, "config-update-poll-interval", config.DefaultPollInterval, "Interval for polling config file for changes")
	flag.IntVar(&opts.HealthPort, "health-port", 8080, "Port for the health/readiness HTTP endpoint")
	flag.StringVar(&opts.MetricsListenAddress, "metrics-listen-address", "", "Private address for Prometheus metrics (empty disables the listener)")
	flag.StringVar(&opts.LogLevel, "log-level", "info", "Log level (trace, debug, info, warn, error, fatal, panic)")
	flag.Parse()

	return opts
}

// Validate checks that all required options are provided and valid.
func (o *Options) parsedLogLevel() (logrus.Level, error) {
	raw := strings.TrimSpace(o.LogLevel)
	if raw == "" {
		raw = "info"
	}
	level, err := logrus.ParseLevel(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid log-level %q: %w", o.LogLevel, err)
	}
	return level, nil
}

func (o *Options) Validate() error {
	if _, err := o.parsedLogLevel(); err != nil {
		return err
	}

	if o.ConfigPath == "" {
		return errors.New("config path is required (use --config-path flag)")
	}

	if _, err := os.Stat(o.ConfigPath); os.IsNotExist(err) {
		return errors.New("config file does not exist: " + o.ConfigPath)
	}

	if o.ValidateOnly {
		return nil
	}

	if o.Name == "" {
		return errors.New("name is required (use --name flag)")
	}

	if o.HealthPort < 1 || o.HealthPort > 65535 {
		return fmt.Errorf("health-port must be between 1 and 65535, got %d", o.HealthPort)
	}

	if !o.DryRun {
		if o.ReportAuthTokenFile == "" {
			return errors.New("report auth token file is required (use --report-auth-token-file flag)")
		}

		if _, err := os.Stat(o.ReportAuthTokenFile); os.IsNotExist(err) {
			return errors.New("report auth token file does not exist: " + o.ReportAuthTokenFile)
		}
	}

	return nil
}

func loadAndValidateConfig(log *logrus.Logger, configPath string, kubeconfigDir string) (*types.ComponentMonitorConfig, error) {
	log.Infof("Loading config from %s", configPath)

	configFile, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var cfg types.ComponentMonitorConfig
	if err := yaml.Unmarshal(configFile, &cfg); err != nil {
		return nil, err
	}

	var errs []error

	frequency, err := time.ParseDuration(cfg.Frequency)
	if err != nil {
		errs = append(errs, fmt.Errorf("failed to parse frequency: %w", err))
	} else if frequency <= 0 {
		errs = append(errs, fmt.Errorf("frequency must be a positive duration, got %q", cfg.Frequency))
	} else {
		log.Infof("Probing Frequency configured to: %s", frequency)
	}

	resolvedBySub := make(map[types.SubComponentRef]time.Duration)
	// Entries are scheduled independently, so a report can hold one junit_monitor's result without
	// a sibling's. Both report Type=junit, so that partial report could update or resolve the
	// sibling's outage.
	junitSubs := sets.New[types.SubComponentRef]()

	for _, component := range cfg.Components {
		resolved, freqErr := resolvedComponentFrequency(component, frequency)
		if freqErr != nil {
			errs = append(errs, freqErr)
		} else if frequency > 0 {
			key := types.SubComponentRef{ComponentSlug: component.ComponentSlug, SubSlug: component.SubComponentSlug}
			if prev, ok := resolvedBySub[key]; ok && prev != resolved {
				errs = append(errs, fmt.Errorf("frequency mismatch for component %s/%s: %s vs %s", component.ComponentSlug, component.SubComponentSlug, prev, resolved))
			}
			resolvedBySub[key] = resolved
		}

		if component.HTTPMonitor != nil {
			retryAfter, retryErr := time.ParseDuration(component.HTTPMonitor.RetryAfter)
			if retryErr != nil {
				errs = append(errs, fmt.Errorf("failed to parse retry after duration for component %s/%s: %w", component.ComponentSlug, component.SubComponentSlug, retryErr))
			} else if freqErr == nil && frequency > 0 && retryAfter > resolved {
				errs = append(errs, fmt.Errorf("retry after duration is greater than frequency for component %s/%s: %s > %s", component.ComponentSlug, component.SubComponentSlug, component.HTTPMonitor.RetryAfter, resolved))
			}
		}

		if component.SystemdMonitor != nil && strings.TrimSpace(component.SystemdMonitor.Unit) == "" {
			errs = append(errs, fmt.Errorf("systemd unit is required for component %s/%s", component.ComponentSlug, component.SubComponentSlug))
		}

		if component.JUnitMonitor != nil {
			if err := validateJUnitMonitor(component); err != nil {
				errs = append(errs, err)
			}
			key := types.SubComponentRef{ComponentSlug: component.ComponentSlug, SubSlug: component.SubComponentSlug}
			if junitSubs.Has(key) {
				errs = append(errs, fmt.Errorf("more than one junit_monitor on component %s/%s; list every job for that sub-component in one junit_monitor", component.ComponentSlug, component.SubComponentSlug))
			}
			junitSubs.Insert(key)
		}

		if component.JiraMonitor != nil {
			if strings.TrimSpace(component.JiraMonitor.URL) == "" {
				errs = append(errs, fmt.Errorf("url is required for jira_monitor on component %s/%s", component.ComponentSlug, component.SubComponentSlug))
			} else if _, ok := utils.ParseHTTPURL(component.JiraMonitor.URL); !ok {
				errs = append(errs, fmt.Errorf("url must be a valid URL for jira_monitor on component %s/%s, got: %s", component.ComponentSlug, component.SubComponentSlug, component.JiraMonitor.URL))
			}
			if strings.TrimSpace(component.JiraMonitor.JQL) == "" {
				errs = append(errs, fmt.Errorf("jql is required for jira_monitor on component %s/%s", component.ComponentSlug, component.SubComponentSlug))
			}
			if severity := string(component.JiraMonitor.Severity); severity != "" && !types.IsValidSeverity(severity) {
				errs = append(errs, fmt.Errorf("invalid severity %q for jira_monitor on component %s/%s", severity, component.ComponentSlug, component.SubComponentSlug))
			}
		}
	}

	setDefaultStepValues(&cfg)
	setDefaultSeverityValues(&cfg)

	if err := validatePrometheusConfiguration(cfg.Components, kubeconfigDir); err != nil {
		errs = append(errs, fmt.Errorf("invalid prometheus location configuration: %w", err))
	}

	if err := apimachineryerrors.NewAggregate(errs); err != nil {
		return nil, err
	}

	log.Infof("Loaded configuration with %d components", len(cfg.Components))
	return &cfg, nil
}

func validateJUnitMonitor(component types.MonitoringComponent) error {
	m := component.JUnitMonitor
	label := component.ComponentSlug + "/" + component.SubComponentSlug
	names := 0
	for _, name := range m.JobNames {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("job_names entries must be non-empty for junit_monitor on component %s", label)
		}
		names++
	}
	if names == 0 {
		return fmt.Errorf("job_names is required for junit_monitor on component %s", label)
	}
	if strings.TrimSpace(m.ArtifactPath) == "" {
		return fmt.Errorf("artifact_path is required for junit_monitor on component %s", label)
	}
	groupBy := strings.TrimSpace(m.GroupBy)
	switch groupBy {
	case "", types.JUnitGroupByJob, types.JUnitGroupByLeaseResourcePrefix:
	default:
		return fmt.Errorf("group_by for junit_monitor on component %s must be %q or %q, got %q", label, types.JUnitGroupByJob, types.JUnitGroupByLeaseResourcePrefix, m.GroupBy)
	}
	checkID := strings.TrimSpace(m.CheckID)
	if m.CheckID != "" && checkID == "" {
		return fmt.Errorf("check_id for junit_monitor on component %s must not be blank", label)
	}
	if checkID != "" && groupBy == types.JUnitGroupByLeaseResourcePrefix {
		return fmt.Errorf("check_id cannot be used with group_by %q for junit_monitor on component %s", types.JUnitGroupByLeaseResourcePrefix, label)
	}
	if m.AlertOnNoRecentRun && groupBy == types.JUnitGroupByLeaseResourcePrefix {
		return fmt.Errorf("alert_on_no_recent_run cannot be used with group_by %q for junit_monitor on component %s", types.JUnitGroupByLeaseResourcePrefix, label)
	}
	if m.AlertOnNoRecentRun {
		maxAge, err := time.ParseDuration(m.MaxAge)
		if err != nil {
			return fmt.Errorf("invalid max_age for junit_monitor on component %s: %w", label, err)
		}
		if maxAge <= 0 {
			return fmt.Errorf("max_age for junit_monitor on component %s must be a positive duration, got %q", label, m.MaxAge)
		}
	} else if strings.TrimSpace(m.MaxAge) != "" {
		maxAge, err := time.ParseDuration(m.MaxAge)
		if err != nil {
			return fmt.Errorf("invalid max_age for junit_monitor on component %s: %w", label, err)
		}
		if maxAge <= 0 {
			return fmt.Errorf("max_age for junit_monitor on component %s must be a positive duration, got %q", label, m.MaxAge)
		}
	}
	if strings.TrimSpace(m.LatestRunGroupWindow) != "" {
		window, err := time.ParseDuration(m.LatestRunGroupWindow)
		if err != nil {
			return fmt.Errorf("invalid latest_run_group_window for junit_monitor on component %s: %w", label, err)
		}
		if window <= 0 {
			return fmt.Errorf("latest_run_group_window for junit_monitor on component %s must be a positive duration, got %q", label, m.LatestRunGroupWindow)
		}
	}
	switch strings.ToLower(strings.TrimSpace(m.ArtifactURLStyle)) {
	case "", types.JUnitArtifactStyleGCS, types.JUnitArtifactStyleGCSWeb:
	default:
		return fmt.Errorf("artifact_url_style for junit_monitor on component %s must be %q or %q, got %q", label, types.JUnitArtifactStyleGCS, types.JUnitArtifactStyleGCSWeb, m.ArtifactURLStyle)
	}
	hr := m.HistoryRuns
	if hr < 0 {
		return fmt.Errorf("history_runs for junit_monitor on component %s must be non-negative", label)
	}
	if hr <= 0 {
		hr = 1
	}
	if hr > 1 {
		ft := m.FailedRunsThreshold
		if ft < 1 {
			return fmt.Errorf("failed_runs_threshold is required and must be >=1 when history_runs >1 for junit_monitor on component %s", label)
		}
		if ft > hr {
			return fmt.Errorf("failed_runs_threshold for junit_monitor on component %s must be <= history_runs (%d), got %d", label, hr, ft)
		}
	}
	return nil
}

func resolvedComponentFrequency(component types.MonitoringComponent, instanceFrequency time.Duration) (time.Duration, error) {
	if strings.TrimSpace(component.Frequency) == "" {
		return instanceFrequency, nil
	}
	freq, err := time.ParseDuration(component.Frequency)
	if err != nil {
		return 0, fmt.Errorf("failed to parse frequency for component %s/%s: %w", component.ComponentSlug, component.SubComponentSlug, err)
	}
	if freq <= 0 {
		return 0, fmt.Errorf("frequency for component %s/%s must be a positive duration, got %q", component.ComponentSlug, component.SubComponentSlug, component.Frequency)
	}
	if freq < instanceFrequency {
		return 0, fmt.Errorf("frequency for component %s/%s (%s) is less than instance frequency (%s)", component.ComponentSlug, component.SubComponentSlug, freq, instanceFrequency)
	}
	return freq, nil
}

// junitProber reports a junit package reading on the orchestrator channel.
type junitProber struct {
	prober *junit.JUnitProber
}

func (p junitProber) Probe(ctx context.Context, results chan<- ProbeResult) {
	inner := make(chan junit.ProbeResult, 1)
	p.prober.Probe(ctx, inner)
	result := <-inner
	results <- ProbeResult{
		ComponentMonitorReportComponentStatus: result.ComponentMonitorReportComponentStatus,
		ProbeType:                             ProbeTypeJUnit,
		Error:                                 result.Error,
	}
}

func createProbers(components []types.MonitoringComponent, instanceFrequency time.Duration, prometheusClients map[string]promclientv1.API, log *logrus.Logger) []scheduledProber {
	var schedule []scheduledProber
	for _, component := range components {
		componentLogger := log.WithFields(logrus.Fields{
			"component":     component.ComponentSlug,
			"sub_component": component.SubComponentSlug,
		})
		freq, err := resolvedComponentFrequency(component, instanceFrequency)
		if err != nil {
			componentLogger.WithField("error", err).Fatal("Failed to resolve probe frequency")
		}
		add := func(probeType string, p Prober) {
			schedule = append(schedule, scheduledProber{prober: p, probeType: probeType, frequency: freq})
		}
		componentLogger.Info("Configuring component monitor probe")
		if component.HTTPMonitor != nil {
			retryAfter, err := time.ParseDuration(component.HTTPMonitor.RetryAfter)
			if err != nil {
				componentLogger.WithField("error", err).Fatal("Failed to parse retry after duration")
			}
			prober := NewHTTPProber(component.ComponentSlug, component.SubComponentSlug, component.HTTPMonitor.URL, component.HTTPMonitor.Code, retryAfter, component.HTTPMonitor.Severity)
			componentLogger.Info("Added HTTP prober for component")
			add(ProbeTypeHTTP, prober)
		}
		if component.PrometheusMonitor != nil {
			locationKey := getPrometheusLocationKey(component.PrometheusMonitor.PrometheusLocation)
			prometheusProber := NewPrometheusProber(component.ComponentSlug, component.SubComponentSlug, prometheusClients[locationKey], component.PrometheusMonitor.Queries)
			componentLogger.Info("Added Prometheus prober for component")
			add(ProbeTypePrometheus, prometheusProber)
		}
		if component.SystemdMonitor != nil {
			systemdProber := NewSystemdProber(component.ComponentSlug, component.SubComponentSlug, component.SystemdMonitor.Unit, component.SystemdMonitor.Severity)
			componentLogger.Info("Added systemd prober for component")
			add(ProbeTypeSystemd, systemdProber)
		}
		if component.JUnitMonitor != nil {
			var maxAge time.Duration
			if strings.TrimSpace(component.JUnitMonitor.MaxAge) != "" {
				parsed, err := time.ParseDuration(component.JUnitMonitor.MaxAge)
				if err != nil {
					componentLogger.WithField("error", err).Fatal("Failed to parse max_age duration")
				}
				maxAge = parsed
			}
			var latestRunGroupWindow time.Duration
			if strings.TrimSpace(component.JUnitMonitor.LatestRunGroupWindow) != "" {
				parsed, err := time.ParseDuration(component.JUnitMonitor.LatestRunGroupWindow)
				if err != nil {
					componentLogger.WithField("error", err).Fatal("Failed to parse latest_run_group_window duration")
				}
				latestRunGroupWindow = parsed
			}
			style := strings.ToLower(strings.TrimSpace(component.JUnitMonitor.ArtifactURLStyle))
			if style == "" {
				style = types.JUnitArtifactStyleGCS
			}
			hr := component.JUnitMonitor.HistoryRuns
			if hr <= 0 {
				hr = 1
			}
			failedRunsThreshold := component.JUnitMonitor.FailedRunsThreshold
			if hr == 1 {
				failedRunsThreshold = 1
			}
			jobNames := make([]string, 0, len(component.JUnitMonitor.JobNames))
			for _, name := range component.JUnitMonitor.JobNames {
				name = strings.TrimSpace(name)
				if name != "" {
					jobNames = append(jobNames, name)
				}
			}
			junitSt := junit.JUnitProberSettings{
				ArtifactURLStyle:         style,
				GCSWebBaseURL:            strings.TrimSpace(component.JUnitMonitor.GCSWebBaseURL),
				HistoryRuns:              hr,
				FailedRunsThreshold:      failedRunsThreshold,
				ArtifactPath:             strings.TrimSpace(component.JUnitMonitor.ArtifactPath),
				TestcasePrefix:           strings.TrimSpace(component.JUnitMonitor.TestcasePrefix),
				CheckID:                  strings.TrimSpace(component.JUnitMonitor.CheckID),
				AlertOnNoRecentRun:       component.JUnitMonitor.AlertOnNoRecentRun,
				MissingArtifactUnhealthy: component.JUnitMonitor.MissingArtifactUnhealthy,
				GroupBy:                  strings.TrimSpace(component.JUnitMonitor.GroupBy),
				LatestRunGroupWindow:     latestRunGroupWindow,
			}
			prober := junit.NewJUnitProber(component.ComponentSlug, component.SubComponentSlug, component.JUnitMonitor.GCSBucket, jobNames, maxAge, component.JUnitMonitor.Severity, junitSt, &http.Client{Timeout: 30 * time.Second})
			componentLogger.Info("Added JUnit prober for component")
			add(ProbeTypeJUnit, junitProber{prober: prober})
		}
		if component.JiraMonitor != nil {
			jiraProber := NewJiraProber(
				component.ComponentSlug,
				component.SubComponentSlug,
				component.JiraMonitor.URL,
				component.JiraMonitor.JQL,
				component.JiraMonitor.Severity,
				&http.Client{Timeout: 30 * time.Second},
			)
			componentLogger.Info("Added Jira prober for component")
			add(ProbeTypeJira, jiraProber)
		}
	}
	return schedule
}

func startOrchestratorWithConfig(config *types.ComponentMonitorConfig, kubeconfigDir, dashboardURL, componentMonitorName, reportAuthToken string, log *logrus.Logger, parentCtx context.Context, metrics *monitorMetrics, stopPrevious func()) (func(), error) {
	frequency, err := time.ParseDuration(config.Frequency)
	if err != nil {
		return nil, fmt.Errorf("failed to parse frequency: %w", err)
	}

	prometheusClients, err := createPrometheusClients(config.Components, kubeconfigDir)
	if err != nil {
		return nil, fmt.Errorf("failed to create prometheus clients: %w", err)
	}

	schedule := createProbers(config.Components, frequency, prometheusClients, log)
	if len(schedule) == 0 {
		return nil, fmt.Errorf("no probers configured")
	}

	if stopPrevious != nil {
		log.Info("Stopping current orchestrator before starting replacement")
		stopPrevious()
	}
	orchestratorCtx, orchestratorCancel := context.WithCancel(parentCtx)
	client := NewReportClient(dashboardURL, componentMonitorName, reportAuthToken, metrics)
	orchestrator := NewProbeOrchestrator(schedule, frequency, client, log, metrics)
	if metrics != nil {
		metrics.cycleCadence.Set(frequency.Seconds())
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		orchestrator.Run(orchestratorCtx)
	}()

	return func() {
		orchestratorCancel()
		<-done
	}, nil
}

func main() {
	log := logrus.New()
	log.SetLevel(logrus.InfoLevel)
	log.SetFormatter(&logrus.TextFormatter{
		FullTimestamp: true,
	})

	opts := NewOptions()

	if err := opts.Validate(); err != nil {
		log.WithField("error", err).Fatal("Invalid command-line options")
	}
	level, err := opts.parsedLogLevel()
	if err != nil {
		log.WithField("error", err).Fatal("Invalid command-line options")
	}
	log.SetLevel(level)
	logrus.SetLevel(level)

	if opts.ValidateOnly {
		if _, err := loadAndValidateConfig(log, opts.ConfigPath, opts.KubeconfigDir); err != nil {
			log.WithField("error", err).Fatal("Config validation failed")
		}
		fmt.Println("Config validation passed")
		return
	}

	loadFunc := func(path string) (*types.ComponentMonitorConfig, error) {
		return loadAndValidateConfig(log, path, opts.KubeconfigDir)
	}

	configManager, err := config.NewManager(opts.ConfigPath, loadFunc, log, opts.ConfigUpdatePollInterval)
	if err != nil {
		log.WithField("error", err).Fatal("Failed to create config manager")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		log.Info("Received interrupt signal, shutting down...")
		cancel()
	}()

	if err := configManager.Watch(ctx); err != nil {
		log.WithField("error", err).Fatal("Failed to start config watcher")
	}

	if opts.DryRun {
		log.Info("Running in dry run mode, will not send report to dashboard")
		monitoringConfig := configManager.Get()
		frequency, err := time.ParseDuration(monitoringConfig.Frequency)
		if err != nil {
			log.WithField("error", err).Fatal("Failed to parse frequency")
		}
		prometheusClients, err := createPrometheusClients(monitoringConfig.Components, opts.KubeconfigDir)
		if err != nil {
			log.WithField("error", err).Fatal("Failed to create prometheus clients")
		}
		schedule := createProbers(monitoringConfig.Components, frequency, prometheusClients, log)
		if len(schedule) == 0 {
			log.Warn("No probers configured, exiting")
			return
		}
		client := NewReportClient(opts.DashboardURL, opts.Name, "", nil)
		orchestrator := NewProbeOrchestrator(schedule, frequency, client, log, nil)
		orchestrator.DryRun(ctx)
		return
	}

	tokenBytes, err := os.ReadFile(opts.ReportAuthTokenFile)
	if err != nil {
		log.WithFields(logrus.Fields{
			"token_file": opts.ReportAuthTokenFile,
			"error":      err,
		}).Fatal("Failed to read report auth token file")
	}
	reportAuthToken := strings.TrimSpace(string(tokenBytes))

	var metrics *monitorMetrics
	if opts.MetricsListenAddress != "" {
		registry := prometheus.NewRegistry()
		metrics = newMonitorMetrics(registry)
		if err := telemetry.Serve(ctx, opts.MetricsListenAddress, registry, log); err != nil {
			log.WithError(err).Fatal("Failed to start private metrics listener")
		}
	}
	stopOrchestrator, err := startOrchestratorWithConfig(configManager.Get(), opts.KubeconfigDir, opts.DashboardURL, opts.Name, reportAuthToken, log, ctx, metrics, nil)
	if err != nil {
		log.WithField("error", err).Fatal("Failed to start orchestrator")
	}
	var orchestratorMu sync.Mutex
	defer func() {
		orchestratorMu.Lock()
		defer orchestratorMu.Unlock()
		stopOrchestrator()
	}()

	healthMux := http.NewServeMux()
	healthMux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	healthServer := &http.Server{
		Addr:    fmt.Sprintf(":%d", opts.HealthPort),
		Handler: healthMux,
	}
	go func() {
		log.Infof("Health endpoint listening on :%d", opts.HealthPort)
		if serveErr := healthServer.ListenAndServe(); serveErr != nil && serveErr != http.ErrServerClosed {
			log.WithField("error", serveErr).Fatal("Health server failed")
		}
	}()

	// If the monitoring config changes, we need to stop the current orchestrator and start a new one with the new config
	configManager.OnUpdate(func(newConfig *types.ComponentMonitorConfig) {
		orchestratorMu.Lock()
		defer orchestratorMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		newStop, startErr := startOrchestratorWithConfig(newConfig, opts.KubeconfigDir, opts.DashboardURL, opts.Name, reportAuthToken, log, ctx, metrics, stopOrchestrator)
		if startErr != nil {
			log.WithField("error", startErr).Error("Failed to start orchestrator with updated monitoringConfig, keeping existing orchestrator")
			return
		}
		stopOrchestrator = newStop
	})

	<-ctx.Done()
	if err := healthServer.Close(); err != nil {
		log.WithField("error", err).Error("Failed to close health server")
	}
}
