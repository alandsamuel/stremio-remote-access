// Package playback reads and controls what Stremio is playing.
package playback

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"

	"stremio-remote/internal/contract"
)

const maxVolume = 200

//go:embed page.js
var pageScript string

type Service struct {
	ev contract.Evaluator
}

var _ contract.Playback = (*Service)(nil)

func New(ev contract.Evaluator) *Service {
	return &Service{ev: ev}
}

// pageCall is the argument of page.js.
type pageCall struct {
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// pageReply is what page.js returns. Every field except Status is only set by the "state" operation.
type pageReply struct {
	Status     string      `json:"status"`
	Title      string      `json:"title"`
	VideoID    string      `json:"videoId"`
	Season     int         `json:"season"`
	Episode    int         `json:"episode"`
	Paused     bool        `json:"paused"`
	Buffering  bool        `json:"buffering"`
	Position   float64     `json:"position"`
	Duration   float64     `json:"duration"`
	Volume     float64     `json:"volume"`
	Muted      bool        `json:"muted"`
	Fullscreen bool        `json:"fullscreen"`
	Audio      []pageTrack `json:"audio"`
	Embedded   []pageTrack `json:"embedded"`
	Addon      []pageTrack `json:"addon"`
}

func (s *Service) State(ctx context.Context) (contract.State, error) {
	reply, err := s.call(ctx, "state", nil)
	if err != nil {
		return contract.State{}, err
	}
	if reply.Status == "idle" {
		return contract.State{Fullscreen: reply.Fullscreen, Audio: []contract.Track{}, Subtitles: []contract.Track{}}, nil
	}
	if err := statusError(reply.Status); err != nil {
		return contract.State{}, fmt.Errorf("read playback: %w", err)
	}
	return contract.State{
		Active:     true,
		Title:      reply.Title,
		VideoID:    reply.VideoID,
		Season:     reply.Season,
		Episode:    reply.Episode,
		Paused:     reply.Paused,
		Buffering:  reply.Buffering,
		Position:   reply.Position,
		Duration:   reply.Duration,
		Volume:     reply.Volume,
		Muted:      reply.Muted,
		Fullscreen: reply.Fullscreen,
		Audio:      displayTracks(reply.Audio, nil),
		Subtitles:  displayTracks(reply.Embedded, reply.Addon),
	}, nil
}

func (s *Service) Do(ctx context.Context, cmd contract.Command) error {
	value, err := parseValue(cmd)
	if err != nil {
		return err
	}
	reply, err := s.call(ctx, cmd.Name, value)
	if err != nil {
		return err
	}
	if err := statusError(reply.Status); err != nil {
		return fmt.Errorf("%s: %w", cmd.Name, err)
	}
	return nil
}

func (s *Service) call(ctx context.Context, op string, value any) (pageReply, error) {
	var reply pageReply
	if err := s.ev.Eval(ctx, pageScript, pageCall{Op: op, Value: value}, &reply); err != nil {
		return pageReply{}, fmt.Errorf("playback %s: %w", op, err)
	}
	return reply, nil
}

func statusError(status string) error {
	switch status {
	case "ok":
		return nil
	case "idle":
		return fmt.Errorf("nothing is playing: %w", contract.ErrNotFound)
	case "invalid":
		return contract.ErrInvalid
	case "unsupported":
		return contract.ErrUnsupported
	default:
		return fmt.Errorf("unexpected page status %q", status)
	}
}

func parseValue(cmd contract.Command) (any, error) {
	switch cmd.Name {
	case "pause", "mute", "fullscreen":
		return decode[bool](cmd)
	case "seek", "volume":
		number, err := decode[float64](cmd)
		if err != nil {
			return nil, err
		}
		if number < 0 || (cmd.Name == "volume" && number > maxVolume) {
			return nil, fmt.Errorf("%s out of range: %w", cmd.Name, contract.ErrInvalid)
		}
		return number, nil
	case "audio", "subtitle":
		id, err := decode[string](cmd)
		if err != nil {
			return nil, err
		}
		if id == "" && cmd.Name == "audio" {
			return nil, fmt.Errorf("audio needs a track: %w", contract.ErrInvalid)
		}
		return id, nil
	default:
		return nil, fmt.Errorf("unknown command: %w", contract.ErrInvalid)
	}
}

// decode goes through a pointer because encoding/json accepts null for any plain type.
// JSON has no NaN or infinity, so those fail here too.
func decode[T any](cmd contract.Command) (T, error) {
	var value *T
	if err := json.Unmarshal(cmd.Value, &value); err != nil || value == nil {
		var zero T
		return zero, fmt.Errorf("%s has a wrong value: %w", cmd.Name, contract.ErrInvalid)
	}
	return *value, nil
}
