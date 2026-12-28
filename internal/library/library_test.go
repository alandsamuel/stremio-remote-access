package library

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"stremio-remote/internal/contract"
)

// fakePage answers each call with the next reply and repeats the last one.
type fakePage struct {
	t             *testing.T
	replies       []string
	err           error
	ignoreContext bool
	requests      []request
}

func (f *fakePage) Eval(ctx context.Context, fn string, arg, out any) error {
	if fn != pageScript {
		f.t.Fatal("the script must be sent unchanged")
	}
	f.requests = append(f.requests, arg.(request))
	if err := ctx.Err(); err != nil && !f.ignoreContext {
		return err
	}
	if f.err != nil {
		return f.err
	}
	body := f.replies[min(len(f.requests), len(f.replies))-1]
	return json.Unmarshal([]byte(body), out)
}

const (
	loadingReply = `{"status":"loading","videoId":"v2"}`
	startedReply = `{"status":"started","videoId":"v2"}`
)

func TestEpisodesDecodesSeries(t *testing.T) {
	page := &fakePage{t: t, replies: []string{`{"series":{"title":"Show","hasNext":true,"episodes":[{"id":"v1","season":1,"episode":1,"current":true}]}}`}}
	got, err := New(page).Episodes(t.Context())
	want := contract.Series{Title: "Show", HasNext: true, Episodes: []contract.Episode{{ID: "v1", Season: 1, Episode: 1, Current: true}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestStreamsKeepsTextVerbatim(t *testing.T) {
	page := &fakePage{t: t, replies: []string{`{"list":{"videoId":"v2","loading":true,"addons":[{"addon":"A","status":"ready","streams":[{"key":"k","name":"A\n4K","description":" x\n👤 1 "}]}]}}`}}
	got, err := New(page).Streams(t.Context(), "v2")
	if err != nil || !got.Loading || got.Addons[0].Status != contract.AddonReady {
		t.Fatalf("got %+v, %v", got, err)
	}
	if s := got.Addons[0].Streams[0]; s.Name != "A\n4K" || s.Description != " x\n👤 1 " {
		t.Fatalf("text changed: %+v", s)
	}
}

func TestPageErrorsMapToContract(t *testing.T) {
	for code, want := range map[string]error{
		"notFound": contract.ErrNotFound, "invalid": contract.ErrInvalid,
		"unavailable": contract.ErrUnavailable, "unsupported": contract.ErrUnsupported, "other": contract.ErrUnsupported,
	} {
		page := &fakePage{t: t, replies: []string{`{"error":"` + code + `"}`}}
		if err := New(page).PlayStream(t.Context(), "v2", "k"); !errors.Is(err, want) {
			t.Errorf("%s: got %v", code, err)
		}
	}
}

func TestEvaluatorErrorIsKept(t *testing.T) {
	page := &fakePage{t: t, err: contract.ErrUnavailable}
	if _, err := New(page).Step(t.Context(), 1); !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestEmptyReplyIsUnsupported(t *testing.T) {
	s := New(&fakePage{t: t, replies: []string{`{}`}})
	_, episodesErr := s.Episodes(t.Context())
	_, streamsErr := s.Streams(t.Context(), "v2")
	_, playErr := s.PlayEpisode(t.Context(), "v2")
	for _, err := range []error{episodesErr, streamsErr, playErr, s.PlayStream(t.Context(), "v2", "k")} {
		if !errors.Is(err, contract.ErrUnsupported) {
			t.Errorf("got %v", err)
		}
	}
}

func TestInvalidInputNeverReachesThePage(t *testing.T) {
	page := &fakePage{t: t}
	s := New(page)
	_, streamsErr := s.Streams(t.Context(), "")
	_, playErr := s.PlayEpisode(t.Context(), "")
	_, stepZero := s.Step(t.Context(), 0)
	_, stepTwo := s.Step(t.Context(), 2)
	for _, err := range []error{streamsErr, playErr, stepZero, stepTwo, s.PlayStream(t.Context(), "v2", ""), s.PlayStream(t.Context(), "", "k")} {
		if !errors.Is(err, contract.ErrInvalid) {
			t.Errorf("got %v", err)
		}
	}
	if len(page.requests) != 0 {
		t.Fatalf("page was called: %+v", page.requests)
	}
}

// fakeClock advances only when the service sleeps.
type fakeClock struct {
	current time.Time
	slept   time.Duration
	onSleep func()
}

func (c *fakeClock) now() time.Time { return c.current }

func (c *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	c.current = c.current.Add(d)
	c.slept += d
	if c.onSleep != nil {
		c.onSleep()
	}
	return ctx.Err()
}

func newWithClock(page *fakePage, clock *fakeClock) *Service {
	return &Service{ev: page, now: clock.now, sleep: clock.sleep}
}

var needsV2 = contract.PlayResult{Outcome: contract.PlayNeedsStream, VideoID: "v2"}

func TestStepWaitsForAddonAndPinsEpisode(t *testing.T) {
	page := &fakePage{t: t, replies: []string{loadingReply, loadingReply, startedReply}}
	got, err := newWithClock(page, &fakeClock{}).Step(t.Context(), 1)
	if err != nil || got != (contract.PlayResult{Outcome: contract.PlayStarted, VideoID: "v2"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	again := request{Op: opPlayEpisode, VideoID: "v2"}
	want := []request{{Op: opPlayEpisode, Delta: 1, Load: true}, again, again}
	if !reflect.DeepEqual(page.requests, want) {
		t.Fatalf("requests: %+v", page.requests)
	}
}

func TestPlayEpisodeNeedsStreamWithoutWaiting(t *testing.T) {
	clock := &fakeClock{}
	page := &fakePage{t: t, replies: []string{`{"status":"needsStream","videoId":"v2"}`}}
	got, err := newWithClock(page, clock).PlayEpisode(t.Context(), "v2")
	if err != nil || got != needsV2 || clock.slept != 0 {
		t.Fatalf("got %+v, %v, slept %v", got, err, clock.slept)
	}
}

func TestPlayEpisodeGivesUpAfterLimit(t *testing.T) {
	clock := &fakeClock{}
	got, err := newWithClock(&fakePage{t: t, replies: []string{loadingReply}}, clock).PlayEpisode(t.Context(), "v2")
	if err != nil || got != needsV2 || clock.slept != addonWaitLimit {
		t.Fatalf("got %+v, %v, slept %v", got, err, clock.slept)
	}
}

func TestPlayEpisodeContextDeadline(t *testing.T) {
	// The first answer arrives just as the deadline passes.
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	page := &fakePage{t: t, replies: []string{loadingReply}, ignoreContext: true}
	got, err := newWithClock(page, &fakeClock{}).PlayEpisode(ctx, "v2")
	if err != nil || got != needsV2 || len(page.requests) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestPlayEpisodeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	page := &fakePage{t: t, replies: []string{loadingReply}}
	_, err := newWithClock(page, &fakeClock{onSleep: cancel}).PlayEpisode(ctx, "v2")
	if !errors.Is(err, context.Canceled) || len(page.requests) != 1 {
		t.Fatalf("got %v after %d calls", err, len(page.requests))
	}
}

// A failed call may have navigated already, so it must be reported and never repeated.
func TestFailedCallIsNotRepeated(t *testing.T) {
	for name, act := range map[string]func(*Service) error{
		"step":        func(s *Service) error { _, err := s.Step(t.Context(), 1); return err },
		"playEpisode": func(s *Service) error { _, err := s.PlayEpisode(t.Context(), "v2"); return err },
		"playStream":  func(s *Service) error { return s.PlayStream(t.Context(), "v2", "k") },
	} {
		page := &fakePage{t: t, err: contract.ErrUnavailable}
		err := act(newWithClock(page, &fakeClock{}))
		if !errors.Is(err, contract.ErrUnavailable) || len(page.requests) != 1 {
			t.Errorf("%s: got %v after %d calls", name, err, len(page.requests))
		}
	}

	page := &fakePage{t: t, replies: []string{loadingReply}}
	clock := &fakeClock{onSleep: func() { page.err = contract.ErrUnavailable }}
	_, err := newWithClock(page, clock).PlayEpisode(t.Context(), "v2")
	if !errors.Is(err, contract.ErrUnavailable) || len(page.requests) != 2 {
		t.Errorf("while waiting: got %v after %d calls", err, len(page.requests))
	}
}

func TestSleepContextStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
