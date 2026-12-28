package main

import (
	"context"
	"testing"

	"stremio-remote/internal/contract"
)

type fakePlayer struct {
	contract.Playback
	state contract.State
	err   error
}

func (f fakePlayer) State(context.Context) (contract.State, error) { return f.state, f.err }

func TestPlayerStatus(t *testing.T) {
	down := contract.ErrUnavailable
	cases := []struct {
		name            string
		player          fakePlayer
		portUp, running bool
		probeErr        error
		want            contract.PlayerStatus
		wantTitle       string
	}{
		{name: "playing", player: fakePlayer{state: contract.State{Active: true, Title: "Show"}}, want: contract.PlayerPlaying, wantTitle: "Show"},
		{name: "paused", player: fakePlayer{state: contract.State{Active: true, Paused: true, Title: "Show"}}, want: contract.PlayerPaused, wantTitle: "Show"},
		{name: "idle", want: contract.PlayerIdle},
		{name: "page loading", player: fakePlayer{err: down}, portUp: true, running: true, want: contract.PlayerIdle},
		{name: "opened without port", player: fakePlayer{err: down}, running: true, want: contract.PlayerRestartNeeded},
		{name: "closed", player: fakePlayer{err: down}, want: contract.PlayerOffline},
		{name: "probe fails", player: fakePlayer{err: down}, probeErr: context.DeadlineExceeded, want: contract.PlayerOffline},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := statusReporter{
				player: c.player,
				probe:  func(context.Context) (bool, bool, error) { return c.portUp, c.running, c.probeErr },
			}
			got, title := s.playerStatus(context.Background())
			if got != c.want || title != c.wantTitle {
				t.Fatalf("got %q %q, want %q %q", got, title, c.want, c.wantTitle)
			}
		})
	}
}
