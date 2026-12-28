package main

import (
	"context"
	"log"
	"time"

	"stremio-remote/internal/config"
	"stremio-remote/internal/contract"
)

const probeTimeout = 3 * time.Second

// statusReporter builds the dashboard status.
type statusReporter struct {
	player contract.Playback
	pair   contract.Pairing
	probe  func(context.Context) (portUp, running bool, err error)
	ports  config.Settings
}

func (s statusReporter) report(ctx context.Context) contract.Status {
	offer, err := s.pair.Offer()
	if err != nil {
		log.Printf("pairing code: %v", err)
	}
	player, title := s.playerStatus(ctx)
	return contract.Status{
		Player:        player,
		Title:         title,
		PhonePort:     s.ports.PhonePort,
		DashboardPort: s.ports.DashboardPort,
		DebugPort:     debugPort,
		Offer:         offer,
		Devices:       s.pair.Devices(),
	}
}

func (s statusReporter) playerStatus(ctx context.Context) (contract.PlayerStatus, string) {
	stateCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	state, err := s.player.State(stateCtx)
	switch {
	case err != nil:
		return s.unreachable(ctx), ""
	case !state.Active:
		return contract.PlayerIdle, ""
	case state.Paused:
		return contract.PlayerPaused, state.Title
	default:
		return contract.PlayerPlaying, state.Title
	}
}

func (s statusReporter) unreachable(ctx context.Context) contract.PlayerStatus {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	portUp, running, err := s.probe(ctx)
	switch {
	case err != nil:
		return contract.PlayerOffline
	case portUp:
		return contract.PlayerIdle // the page is still loading
	case running:
		return contract.PlayerRestartNeeded
	default:
		return contract.PlayerOffline
	}
}
