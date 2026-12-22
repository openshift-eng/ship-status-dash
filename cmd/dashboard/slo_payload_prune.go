package main

import (
	"context"
	"time"

	"github.com/sirupsen/logrus"

	"ship-status-dash/pkg/config"
	"ship-status-dash/pkg/repositories"
	"ship-status-dash/pkg/slo"
	"ship-status-dash/pkg/types"
)

type SLOPayloadPruner struct {
	configManager *config.Manager[types.DashboardConfig]
	sloRepo       repositories.SLOWorkspaceRepository
	checkInterval time.Duration
	logger        *logrus.Logger
}

func NewSLOPayloadPruner(configManager *config.Manager[types.DashboardConfig], sloRepo repositories.SLOWorkspaceRepository, checkInterval time.Duration, logger *logrus.Logger) *SLOPayloadPruner {
	return &SLOPayloadPruner{
		configManager: configManager,
		sloRepo:       sloRepo,
		checkInterval: checkInterval,
		logger:        logger,
	}
}

func (p *SLOPayloadPruner) Start(ctx context.Context) {
	if p.checkInterval <= 0 {
		p.logger.WithField("check_interval", p.checkInterval).Error("Payload pruner disabled: interval must be positive")
		return
	}
	p.logger.WithField("check_interval", p.checkInterval).Info("Starting payload pruner")
	ticker := time.NewTicker(p.checkInterval)
	defer ticker.Stop()

	p.prune()
	for {
		select {
		case <-ctx.Done():
			p.logger.Info("Stopping payload pruner")
			return
		case <-ticker.C:
			p.prune()
		}
	}
}

func (p *SLOPayloadPruner) prune() {
	logger := p.logger.WithField("check", "slo_payload_prune")
	logger.Info("Pruning expired payload items")

	cfg := p.configManager.Get()
	if cfg == nil {
		return
	}
	now := time.Now().UTC()
	for i := range cfg.TeamSLOs {
		sloCfg := &cfg.TeamSLOs[i]
		ws := sloCfg.Workspace()
		if ws == nil || !slo.KnownWorkspace(ws.Kind, ws.SchemaVersion) {
			continue
		}
		teamLogger := logger.WithField("team", sloCfg.Team)
		err := p.sloRepo.PruneTeamItems(sloCfg.Team, func(items []types.SLOWorkspaceItem) []uint {
			ids, err := slo.PruneIDs(now, ws, items)
			if err != nil {
				teamLogger.WithField("error", err).Error("Failed to select payload items")
				return nil
			}
			return ids
		})
		if err != nil {
			teamLogger.WithField("error", err).Error("Failed to prune payload items")
		}
	}
}
