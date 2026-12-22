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
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"gopkg.in/yaml.v3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	apimachineryerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"

	"ship-status-dash/pkg/auth"
	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/outage"
	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/slo"
	"ship-status-dash/pkg/telemetry"
	"ship-status-dash/pkg/types"
	"ship-status-dash/pkg/utils"
)

// Options contains command-line configuration options for the dashboard server.
type Options struct {
	ConfigPath                string
	Port                      string
	MetricsListenAddress      string
	DatabaseDSN               string
	HMACSecretFile            string
	CORSOrigin                string
	KubeconfigPath            string
	ValidateOnly              bool
	AbsentReportCheckInterval time.Duration
	PayloadPruneInterval      time.Duration
	ConfigUpdatePollInterval  time.Duration
	DashboardBaseURL          string
	SlackWorkspaceURL         string
}

// NewOptions parses command-line flags and returns a new Options instance.
func NewOptions() *Options {
	opts := &Options{}

	flag.StringVar(&opts.ConfigPath, "config", "", "Path to config file")
	flag.StringVar(&opts.Port, "port", "8080", "Port to listen on")
	flag.StringVar(&opts.MetricsListenAddress, "metrics-listen-address", "", "Private address for Prometheus metrics (empty disables the listener)")
	flag.StringVar(&opts.DatabaseDSN, "dsn", "", "PostgreSQL DSN connection string")
	flag.StringVar(&opts.HMACSecretFile, "hmac-secret-file", "", "File containing HMAC secret")
	flag.StringVar(&opts.CORSOrigin, "cors-origin", "*", "CORS allowed origin")
	flag.StringVar(&opts.KubeconfigPath, "kubeconfig", "", "Path to kubeconfig file (empty string uses in-cluster config)")
	flag.DurationVar(&opts.AbsentReportCheckInterval, "absent-report-check-interval", 5*time.Minute, "Interval for checking absent monitored component reports")
	flag.DurationVar(&opts.PayloadPruneInterval, "payload-prune-interval", 30*time.Minute, "Interval for deleting payload items outside retention")
	flag.DurationVar(&opts.PayloadPruneInterval, "trt-payload-prune-interval", 30*time.Minute, "Compatibility alias for --payload-prune-interval")
	flag.DurationVar(&opts.ConfigUpdatePollInterval, "config-update-poll-interval", config.DefaultPollInterval, "Interval for polling config file for changes")
	flag.BoolVar(&opts.ValidateOnly, "validate-only", false, "Validate config and exit without starting the server")
	flag.StringVar(&opts.DashboardBaseURL, "dashboard-base-url", "", "Dashboard base URL for links in Slack messages. Required if Slack reporting is enabled.")
	flag.StringVar(&opts.DashboardBaseURL, "slack-base-url", "", "Compatibility alias for --dashboard-base-url")
	flag.StringVar(&opts.SlackWorkspaceURL, "slack-workspace-url", "https://rhsandbox.slack.com/", "Slack workspace URL for constructing thread links. Required if slack reporting is enabled.")
	flag.Parse()

	return opts
}

// Validate checks that all required options are provided and valid.
func (o *Options) Validate() error {
	var errs []error

	if o.ConfigPath == "" {
		errs = append(errs, errors.New("config path is required (use --config flag)"))
	} else if _, err := os.Stat(o.ConfigPath); os.IsNotExist(err) {
		errs = append(errs, errors.New("config file does not exist: "+o.ConfigPath))
	}

	if o.ValidateOnly {
		return apimachineryerrors.NewAggregate(errs)
	}

	if o.Port == "" {
		errs = append(errs, errors.New("port cannot be empty"))
	}

	if o.DatabaseDSN == "" {
		errs = append(errs, errors.New("database DSN is required (use --dsn flag)"))
	}

	if os.Getenv("SKIP_AUTH") != "1" {
		if o.HMACSecretFile == "" {
			errs = append(errs, errors.New("hmac secret file is required (use --hmac-secret-file flag)"))
		} else if _, err := os.Stat(o.HMACSecretFile); os.IsNotExist(err) {
			errs = append(errs, errors.New("hmac secret file does not exist: "+o.HMACSecretFile))
		}
	}

	if os.Getenv("SLACK_BOT_TOKEN") != "" {
		if o.DashboardBaseURL == "" {
			errs = append(errs, errors.New("dashboard-base-url is required when SLACK_BOT_TOKEN is set (use --dashboard-base-url flag)"))
		}
		if o.SlackWorkspaceURL == "" {
			errs = append(errs, errors.New("slack-workspace-url is required when SLACK_BOT_TOKEN is set (use --slack-workspace-url flag)"))
		}
	}

	return apimachineryerrors.NewAggregate(errs)
}

func setupLogger() *logrus.Logger {
	log := logrus.New()
	log.SetLevel(logrus.InfoLevel)
	log.SetFormatter(&logrus.TextFormatter{
		FullTimestamp: true,
	})
	return log
}

func loadAndValidateConfig(log *logrus.Logger, configPath string) (*types.DashboardConfig, error) {
	log.Infof("Loading config from %s", configPath)

	configFile, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var cfg types.DashboardConfig
	if err := yaml.Unmarshal(configFile, &cfg); err != nil {
		return nil, err
	}

	var errs []error

	cfg.AssignSlugs()
	componentSlugs := sets.New[string]()
	for _, component := range cfg.Components {
		if len(component.Owners) == 0 {
			errs = append(errs, fmt.Errorf("component must have at least one owner: %s", component.Name))
		}
		if componentSlugs.Has(component.Slug) {
			errs = append(errs, fmt.Errorf("duplicate component slug %q (component %q)", component.Slug, component.Name))
		}
		componentSlugs.Insert(component.Slug)
		subSlugs := sets.New[string]()
		for index := range component.Subcomponents {
			sub := &component.Subcomponents[index]
			if subSlugs.Has(sub.Slug) {
				errs = append(errs, fmt.Errorf("duplicate sub-component slug %q in component %q", sub.Slug, component.Name))
			}
			subSlugs.Insert(sub.Slug)
			if sub.ReportThreshold <= 0 {
				sub.ReportThreshold = types.DefaultReportThreshold
			}
		}
	}

	if err := cfg.ValidateTeamSLOs(slo.KnownWorkspace, slo.ValidateSettings); err != nil {
		errs = append(errs, err)
	}
	if err := slo.ValidateSlackNotifications(&cfg); err != nil {
		errs = append(errs, err)
	}

	for _, component := range cfg.Components {
		for _, sub := range component.Subcomponents {
			if sub.Monitoring != nil {
				frequency, err := time.ParseDuration(sub.Monitoring.Frequency)
				if err != nil || frequency <= 0 {
					errs = append(errs, fmt.Errorf("monitoring.frequency for %s/%s must be a positive duration, got %q", component.Name, sub.Name, sub.Monitoring.Frequency))
				}
			}
			for _, tagName := range sub.Tags {
				found := false
				for _, configTag := range cfg.Tags {
					if utils.Slugify(configTag.Name) == utils.Slugify(tagName) {
						found = true
						break
					}
				}
				if !found {
					if len(cfg.Tags) == 0 {
						errs = append(errs, fmt.Errorf("tag %q used on sub-component %s/%s but no tags are defined in config", tagName, component.Name, sub.Name))
					} else {
						errs = append(errs, fmt.Errorf("tag %q used on sub-component %s/%s but not defined in config tags", tagName, component.Name, sub.Name))
					}
				}
			}
		}
	}

	if err := apimachineryerrors.NewAggregate(errs); err != nil {
		return nil, err
	}

	log.Infof("Loaded configuration with %d components", len(cfg.Components))
	return &cfg, nil
}

func connectDatabase(log *logrus.Logger, dsn string) *gorm.DB {
	log.Info("Connecting to PostgreSQL database")
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
		// Required for errors.Is checks against gorm.ErrDuplicatedKey to work
		TranslateError: true,
	})
	if err != nil {
		log.WithField("error", err).Fatal("Failed to connect to database")
	}
	return db
}

func getHMACSecret(log *logrus.Logger, path string) []byte {
	if os.Getenv("SKIP_AUTH") == "1" {
		return []byte{}
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		log.WithField("error", err).Warn("Failed to read HMAC secret file")
		return []byte{}
	}
	return []byte(strings.TrimSpace(string(secret)))
}

func extractRoverGroups(config *types.DashboardConfig) []string {
	groupSet := sets.NewString()
	for _, component := range config.Components {
		for _, owner := range component.Owners {
			if owner.RoverGroup != "" {
				groupSet.Insert(owner.RoverGroup)
			}
		}
	}
	for _, slo := range config.TeamSLOs {
		for _, owner := range slo.Owners {
			if owner.RoverGroup != "" {
				groupSet.Insert(owner.RoverGroup)
			}
		}
	}

	return groupSet.List()
}

func loadGroupMembership(log *logrus.Logger, config *types.DashboardConfig, kubeconfigPath string) *auth.GroupMembershipCache {
	groupNames := extractRoverGroups(config)
	if len(groupNames) == 0 {
		log.Info("No rover_groups configured, skipping group membership loading")
		return auth.NewGroupMembershipCache(log)
	}

	log.WithField("group_count", len(groupNames)).Info("Loading group membership from OpenShift")
	cache := auth.NewGroupMembershipCache(log)
	if err := cache.LoadGroups(groupNames, kubeconfigPath); err != nil {
		log.WithField("error", err).Fatal("Failed to load group membership")
	}

	log.Info("Successfully loaded group membership")
	return cache
}

func main() {
	log := setupLogger()
	opts := NewOptions()

	if err := opts.Validate(); err != nil {
		log.WithField("error", err).Fatal("Invalid command-line options")
	}

	if opts.ValidateOnly {
		if _, err := loadAndValidateConfig(log, opts.ConfigPath); err != nil {
			log.WithField("error", err).Fatal("Config validation failed")
		}
		fmt.Println("Config validation passed")
		return
	}

	loadFunc := func(path string) (*types.DashboardConfig, error) {
		return loadAndValidateConfig(log, path)
	}

	configManager, err := config.NewManager(opts.ConfigPath, loadFunc, log, opts.ConfigUpdatePollInterval)
	if err != nil {
		log.WithField("error", err).Fatal("Failed to create config manager")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := configManager.Watch(ctx); err != nil {
		log.WithField("error", err).Fatal("Failed to start config watcher")
	}

	db := connectDatabase(log, opts.DatabaseDSN)
	var metrics *dashboardMetrics
	var registry *prometheus.Registry
	if opts.MetricsListenAddress != "" {
		registry = prometheus.NewRegistry()
		metrics = newDashboardMetrics(registry)
		sqlDB, err := db.DB()
		if err != nil {
			log.WithError(err).Fatal("Failed to get database connection pool")
		}
		telemetry.RegisterPool(registry, sqlDB)
		db = telemetry.WithDatabaseMetrics(db, registry)
	}
	pingRepo := repositories.NewGORMComponentPingRepository(db)
	if registry != nil {
		freshness := newReportFreshness(configManager.Get, pingRepo.ListPersistedReportPings)
		registry.MustRegister(freshness)
		if err := telemetry.Serve(ctx, opts.MetricsListenAddress, registry, log); err != nil {
			log.WithError(err).Fatal("Failed to start private metrics listener")
		}
		go freshness.run(ctx, log)
	}
	hmacSecret := getHMACSecret(log, opts.HMACSecretFile)
	groupCache := loadGroupMembership(log, configManager.Get(), opts.KubeconfigPath)

	configManager.OnUpdate(func(newConfig *types.DashboardConfig) {
		log.Info("Config updated, reloading group membership")
		newGroups := extractRoverGroups(newConfig)
		if err := groupCache.LoadGroups(newGroups, opts.KubeconfigPath); err != nil {
			log.WithField("error", err).Error("Failed to reload group membership")
		} else {
			log.Info("Successfully reloaded group membership")
		}
	})

	var slackClient *slack.Client
	slackToken := os.Getenv("SLACK_BOT_TOKEN")
	if slackToken != "" {
		slackClient = slack.New(slackToken)
		log.Info("Slack integration enabled")
	} else {
		log.Info("Slack integration disabled (SLACK_BOT_TOKEN not set)")
		configManager.OnUpdate(func(cfg *types.DashboardConfig) {
			warnDisabledSLONotifications(log, cfg)
		})
		warnDisabledSLONotifications(log, configManager.Get())
	}

	outageManager := outage.NewDBOutageManager(
		db,
		slackClient,
		configManager,
		opts.DashboardBaseURL,
		opts.SlackWorkspaceURL,
		log,
	)

	if err := outageManager.ResolveActiveOutagesForMissingSubComponents(configManager.Get(), outage.ConfigReloadResolverUser); err != nil {
		log.WithField("error", err).Error("Failed to resolve outages for sub-components removed from configuration")
	}
	configManager.OnUpdate(func(newConfig *types.DashboardConfig) {
		if err := outageManager.ResolveActiveOutagesForMissingSubComponents(newConfig, outage.ConfigReloadResolverUser); err != nil {
			log.WithField("error", err).Error("Failed to resolve outages after config reload")
		}
	})

	triageNoteRepo := repositories.NewGORMTriageNoteRepository(db)
	outageLinkRepo := repositories.NewGORMOutageLinkRepository(db)
	sloRepo := repositories.NewGORMSLOWorkspaceRepository(db)
	if slackClient != nil {
		notifier := newSLONotifier(configManager, sloRepo.ListByTeam, slackClient, opts.DashboardBaseURL, log)
		go notifier.Start(ctx)
	}
	server := NewServer(configManager, log, opts.CORSOrigin, hmacSecret, groupCache, outageManager, pingRepo, triageNoteRepo, outageLinkRepo, sloRepo, metrics)

	absentReportChecker := NewAbsentMonitoredComponentReportChecker(configManager, outageManager, pingRepo, opts.AbsentReportCheckInterval, log)
	go absentReportChecker.Start(ctx)

	payloadPruner := NewSLOPayloadPruner(configManager, sloRepo, opts.PayloadPruneInterval, log)
	go payloadPruner.Start(ctx)

	suspectedExpiryChecker := NewSuspectedOutageExpiryChecker(outageManager, 30*time.Minute, log)
	go suspectedExpiryChecker.Start(ctx)

	addr := ":" + opts.Port
	go func() {
		if err := server.Start(addr); err != nil && err != http.ErrServerClosed {
			log.WithFields(logrus.Fields{
				"address": addr,
				"error":   err,
			}).Fatal("Server failed to start")
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	shutdownCtx, shutdownCancel := context.WithTimeout(ctx, 5*time.Second)
	defer shutdownCancel()
	if err := server.Stop(shutdownCtx); err != nil {
		log.WithField("error", err).Error("Graceful shutdown failed")
	}
}
