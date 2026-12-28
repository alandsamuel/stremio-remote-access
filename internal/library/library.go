// Package library searches titles, lists their episodes and streams, and starts them.
package library

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"stremio-remote/internal/contract"
)

const (
	addonWaitLimit    = 8 * time.Second
	addonPollInterval = 500 * time.Millisecond
	maxQueryLength    = 200
)

//go:embed page.js
var pageScript string

type operation string

const (
	opSearch      operation = "search"
	opTitle       operation = "title"
	opPlayTrailer operation = "playTrailer"
	opEpisodes    operation = "episodes"
	opStreams     operation = "streams"
	opPlayStream  operation = "playStream"
	opPlayEpisode operation = "playEpisode"
)

type request struct {
	Op      operation          `json:"op"`
	Query   string             `json:"query,omitempty"`
	Title   *contract.TitleRef `json:"title,omitempty"` // nil means the playing title
	VideoID string             `json:"videoId,omitempty"`
	Key     string             `json:"key,omitempty"`
	Delta   int                `json:"delta,omitempty"`
	Load    bool               `json:"load,omitempty"`
}

// statusLoading is internal to the page script: the addon has not answered yet.
const statusLoading = "loading"

type reply struct {
	Error   string                  `json:"error"`
	Status  string                  `json:"status"`
	VideoID string                  `json:"videoId"`
	Results *contract.SearchResults `json:"results"`
	Title   *contract.Title         `json:"title"`
	Series  *contract.Series        `json:"series"`
	List    *contract.StreamList    `json:"list"`
}

// Service implements contract.Library on top of the app's own core state.
type Service struct {
	ev    contract.Evaluator
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error // returns early with ctx.Err()
}

var _ contract.Library = (*Service)(nil)

func New(ev contract.Evaluator) *Service {
	return &Service{ev: ev, now: time.Now, sleep: sleepContext}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Search starts on the first call for a query; later calls only read progress.
func (s *Service) Search(ctx context.Context, query string) (contract.SearchResults, error) {
	query = strings.TrimSpace(query)
	if query == "" || len(query) > maxQueryLength {
		return contract.SearchResults{}, fmt.Errorf("%w: search text is missing or too long", contract.ErrInvalid)
	}
	r, err := s.call(ctx, request{Op: opSearch, Query: query})
	if err != nil {
		return contract.SearchResults{}, err
	}
	if r.Results == nil {
		return contract.SearchResults{}, unexpectedReply(opSearch)
	}
	for _, group := range r.Results.Groups {
		for i := range group.Items {
			group.Items[i].Poster = publicPoster(group.Items[i].Poster)
		}
	}
	return *r.Results, nil
}

// Title starts loading on the first call; later calls only read progress.
func (s *Service) Title(ctx context.Context, title contract.TitleRef) (contract.Title, error) {
	if title.Type == "" || title.ID == "" {
		return contract.Title{}, fmt.Errorf("%w: title is incomplete", contract.ErrInvalid)
	}
	r, err := s.call(ctx, request{Op: opTitle, Title: &title})
	if err != nil {
		return contract.Title{}, err
	}
	if r.Title == nil {
		return contract.Title{}, unexpectedReply(opTitle)
	}
	r.Title.Poster = publicPoster(r.Title.Poster)
	return *r.Title, nil
}

// PlayTrailer returns ErrNotFound when the title has no trailer or is no longer open in the app.
func (s *Service) PlayTrailer(ctx context.Context, title contract.TitleRef) error {
	if title.Type == "" || title.ID == "" {
		return fmt.Errorf("%w: title is incomplete", contract.ErrInvalid)
	}
	r, err := s.call(ctx, request{Op: opPlayTrailer, Title: &title})
	if err != nil {
		return err
	}
	if r.Status != string(contract.PlayStarted) {
		return unexpectedReply(opPlayTrailer)
	}
	return nil
}

// publicPoster returns the link without its query, or "" when the host is not a known public one.
func publicPoster(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !slices.Contains(contract.PosterHosts, u.Host) {
		return ""
	}
	return "https://" + u.Host + u.EscapedPath()
}

// Episodes returns ErrNotFound when nothing is playing and ErrUnavailable while metadata loads.
func (s *Service) Episodes(ctx context.Context) (contract.Series, error) {
	r, err := s.call(ctx, request{Op: opEpisodes})
	if err != nil {
		return contract.Series{}, err
	}
	if r.Series == nil {
		return contract.Series{}, unexpectedReply(opEpisodes)
	}
	return *r.Series, nil
}

// Streams starts loading on the first call for a video; later calls only read progress.
func (s *Service) Streams(ctx context.Context, title contract.TitleRef, videoID string) (contract.StreamList, error) {
	if videoID == "" {
		return contract.StreamList{}, fmt.Errorf("%w: video is missing", contract.ErrInvalid)
	}
	chosen, err := optionalTitle(title)
	if err != nil {
		return contract.StreamList{}, err
	}
	r, err := s.call(ctx, request{Op: opStreams, Title: chosen, VideoID: videoID})
	if err != nil {
		return contract.StreamList{}, err
	}
	if r.List == nil {
		return contract.StreamList{}, unexpectedReply(opStreams)
	}
	return *r.List, nil
}

// PlayStream returns ErrNotFound when the key is not in the app's current list for videoID.
func (s *Service) PlayStream(ctx context.Context, title contract.TitleRef, videoID, streamKey string) error {
	if videoID == "" || streamKey == "" {
		return fmt.Errorf("%w: video or stream is missing", contract.ErrInvalid)
	}
	chosen, err := optionalTitle(title)
	if err != nil {
		return err
	}
	r, err := s.call(ctx, request{Op: opPlayStream, Title: chosen, VideoID: videoID, Key: streamKey})
	if err != nil {
		return err
	}
	if r.Status != string(contract.PlayStarted) {
		return unexpectedReply(opPlayStream)
	}
	return nil
}

// optionalTitle returns nil for the playing title.
func optionalTitle(title contract.TitleRef) (*contract.TitleRef, error) {
	if title == (contract.TitleRef{}) {
		return nil, nil
	}
	if title.Type == "" || title.ID == "" {
		return nil, fmt.Errorf("%w: title is incomplete", contract.ErrInvalid)
	}
	return &title, nil
}

// PlayEpisode continues with the matching stream, or reports PlayNeedsStream when there is none.
func (s *Service) PlayEpisode(ctx context.Context, videoID string) (contract.PlayResult, error) {
	if videoID == "" {
		return contract.PlayResult{}, fmt.Errorf("%w: video is missing", contract.ErrInvalid)
	}
	return s.play(ctx, request{Op: opPlayEpisode, VideoID: videoID, Load: true})
}

// Step returns ErrNotFound when there is no playable episode in that direction.
func (s *Service) Step(ctx context.Context, delta int) (contract.PlayResult, error) {
	if delta != -1 && delta != 1 {
		return contract.PlayResult{}, fmt.Errorf("%w: step must be -1 or 1", contract.ErrInvalid)
	}
	return s.play(ctx, request{Op: opPlayEpisode, Delta: delta, Load: true})
}

// play asks again, in short separate calls, until the playing stream's addon has answered or time
// runs out. Only a "loading" answer is repeated: a failed call may already have switched the episode.
func (s *Service) play(ctx context.Context, req request) (contract.PlayResult, error) {
	giveUpAt := s.now().Add(addonWaitLimit)
	result, isLoading, err := s.tryPlay(ctx, req)
	for err == nil && isLoading && s.now().Before(giveUpAt) {
		if err = s.sleep(ctx, addonPollInterval); err == nil {
			// Pin the episode: a step must not be resolved again from a newer player state.
			var next contract.PlayResult
			next, isLoading, err = s.tryPlay(ctx, request{Op: opPlayEpisode, VideoID: result.VideoID})
			if err == nil {
				result = next
			}
		}
	}
	if err != nil {
		if isWaiting := result.VideoID != ""; isWaiting && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return result, nil
		}
		return contract.PlayResult{}, err
	}
	return result, nil
}

// tryPlay reports PlayNeedsStream with isLoading set while the addon has not answered.
func (s *Service) tryPlay(ctx context.Context, req request) (result contract.PlayResult, isLoading bool, err error) {
	r, err := s.call(ctx, req)
	if err != nil {
		return contract.PlayResult{}, false, err
	}
	result = contract.PlayResult{Outcome: contract.PlayNeedsStream, VideoID: r.VideoID}
	switch r.Status {
	case string(contract.PlayStarted):
		result.Outcome = contract.PlayStarted
	case string(contract.PlayNeedsStream):
	case statusLoading:
		isLoading = true
	default:
		return contract.PlayResult{}, false, unexpectedReply(opPlayEpisode)
	}
	return result, isLoading, nil
}

func (s *Service) call(ctx context.Context, req request) (reply, error) {
	var r reply
	if err := s.ev.Eval(ctx, pageScript, req, &r); err != nil {
		return reply{}, fmt.Errorf("library %s: %w", req.Op, err)
	}
	if err := replyError(r.Error); err != nil {
		return reply{}, fmt.Errorf("library %s: %w", req.Op, err)
	}
	return r, nil
}

func replyError(code string) error {
	switch code {
	case "":
		return nil
	case "notFound":
		return contract.ErrNotFound
	case "invalid":
		return contract.ErrInvalid
	case "unavailable":
		return contract.ErrUnavailable
	default:
		return contract.ErrUnsupported
	}
}

func unexpectedReply(op operation) error {
	return fmt.Errorf("library %s: unexpected reply: %w", op, contract.ErrUnsupported)
}
