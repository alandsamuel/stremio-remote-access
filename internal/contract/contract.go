// Package contract holds the types shared by every other package.
package contract

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrUnavailable  = errors.New("stremio is not reachable")
	ErrUnsupported  = errors.New("not supported by this stremio version")
	ErrInvalid      = errors.New("invalid request")
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("wrong or expired pairing code")
	ErrRateLimited  = errors.New("too many attempts")
	// ErrRestartNeeded means Stremio runs without the debug port, so only a restart makes it controllable.
	ErrRestartNeeded = errors.New("stremio was opened without remote control")
)

// Evaluator runs fn, a JavaScript function expression, inside the Stremio page.
// arg is passed as JSON data, never as code. The awaited result is decoded into out.
type Evaluator interface {
	Eval(ctx context.Context, fn string, arg, out any) error
}

// Key is one keyboard key as Chrome describes it. Text is what the key types, if anything.
type Key struct {
	Name string
	Code int
	Text string
}

// KeyPresser sends real key events to the Stremio page, so the app's own keyboard navigation does the work.
type KeyPresser interface {
	PressKey(ctx context.Context, key Key) error
}

type TrackSource string

const (
	SourceEmbedded TrackSource = "embedded"
	SourceAddon    TrackSource = "addon"
)

type Track struct {
	ID       string      `json:"id"`
	Lang     string      `json:"lang"` // as declared by the file or addon, may be empty
	Label    string      `json:"label"`
	Source   TrackSource `json:"source"`
	Addon    string      `json:"addon,omitempty"`
	Selected bool        `json:"selected"`
}

// State is what the phone shows while playing. Position and Duration are seconds, Volume is 0-200.
type State struct {
	Active     bool    `json:"active"`
	Title      string  `json:"title"`
	VideoID    string  `json:"videoId"`
	Season     int     `json:"season"`
	Episode    int     `json:"episode"`
	Paused     bool    `json:"paused"`
	Buffering  bool    `json:"buffering"`
	Position   float64 `json:"position"`
	Duration   float64 `json:"duration"`
	Volume     float64 `json:"volume"`
	Muted      bool    `json:"muted"`
	Fullscreen bool    `json:"fullscreen"`
	Audio      []Track `json:"audio"`     // already in display order
	Subtitles  []Track `json:"subtitles"` // already in display order, without "Off"
}

// Command names and values:
//
//	pause bool, seek seconds, volume 0-200, mute bool, fullscreen bool,
//	audio track id, subtitle track id ("" turns subtitles off)
type Command struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

type Playback interface {
	State(ctx context.Context) (State, error)
	Do(ctx context.Context, cmd Command) error
}

type Episode struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Season   int    `json:"season"` // 0 means specials
	Episode  int    `json:"episode"`
	Released string `json:"released"` // RFC 3339, may be empty
	Watched  bool   `json:"watched"`
	Upcoming bool   `json:"upcoming"`
	Current  bool   `json:"current"`
}

type Series struct {
	Title    string    `json:"title"`
	Episodes []Episode `json:"episodes"` // empty for a movie
	HasPrev  bool      `json:"hasPrev"`
	HasNext  bool      `json:"hasNext"`
}

// Stream text is shown exactly as the addon wrote it, line breaks included.
type Stream struct {
	Key         string `json:"key"` // opaque, valid only for the video it was listed for
	Name        string `json:"name"`
	Description string `json:"description"`
	LastUsed    bool   `json:"lastUsed"`
	Continues   bool   `json:"continues"` // same addon and bingeGroup as the playing stream
}

type AddonStatus string

const (
	AddonLoading AddonStatus = "loading"
	AddonReady   AddonStatus = "ready"
	AddonError   AddonStatus = "error"
)

type AddonStreams struct {
	Addon   string      `json:"addon"`
	Status  AddonStatus `json:"status"`
	Streams []Stream    `json:"streams"`
}

type StreamList struct {
	VideoID string         `json:"videoId"`
	Loading bool           `json:"loading"` // true until every addon has answered
	Addons  []AddonStreams `json:"addons"`
}

// PosterHosts are the public image hosts phones may load posters from.
// Other addons' poster links are dropped because they can contain private keys.
var PosterHosts = []string{
	"images.metahub.space",
	"live.metahub.space", // images.metahub.space redirects here
	"media.kitsu.app",
	"media.kitsu.io",
	"cdn.myanimelist.net",
	"image.tmdb.org",
	"m.media-amazon.com",
}

// TitleRef names a movie or series the way the addons do. The zero value means the playing title.
type TitleRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type SearchItem struct {
	TitleRef
	Name   string `json:"name"`
	Year   string `json:"year"`   // as the addon wrote it, for example "2021-2023"
	Poster string `json:"poster"` // empty when its host is not in PosterHosts
}

// SearchGroup is one catalog of one addon.
type SearchGroup struct {
	Name   string       `json:"name"`
	Type   string       `json:"type"`
	Addon  string       `json:"addon"`
	Status AddonStatus  `json:"status"`
	Items  []SearchItem `json:"items"`
}

type SearchResults struct {
	Loading bool          `json:"loading"` // true until every catalog has answered
	Groups  []SearchGroup `json:"groups"`
}

// Title is a movie or series picked from the search results. VideoID is set when there is something to play
// without choosing an episode. Everything else is empty while Loading.
type Title struct {
	Loading     bool      `json:"loading"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Year        string    `json:"year"`
	Poster      string    `json:"poster"`
	VideoID     string    `json:"videoId"`
	HasTrailer  bool      `json:"hasTrailer"`
	Episodes    []Episode `json:"episodes"`
}

type PlayOutcome string

const (
	PlayStarted     PlayOutcome = "started"
	PlayNeedsStream PlayOutcome = "needsStream" // the phone must show the stream list for VideoID
)

type PlayResult struct {
	Outcome PlayOutcome `json:"outcome"`
	VideoID string      `json:"videoId"`
}

type Library interface {
	Search(ctx context.Context, query string) (SearchResults, error)
	Title(ctx context.Context, title TitleRef) (Title, error)
	PlayTrailer(ctx context.Context, title TitleRef) error // title must be the one last opened
	Episodes(ctx context.Context) (Series, error)
	Streams(ctx context.Context, title TitleRef, videoID string) (StreamList, error)
	PlayStream(ctx context.Context, title TitleRef, videoID, streamKey string) error
	PlayEpisode(ctx context.Context, videoID string) (PlayResult, error)
	Step(ctx context.Context, delta int) (PlayResult, error) // -1 previous, +1 next
}

// Navigator moves the highlight in the Stremio window.
// Keys: up, down, left, right, enter, back, home.
type Navigator interface {
	Press(ctx context.Context, key string) error
}

type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	PairedAt time.Time `json:"pairedAt"`
	LastSeen time.Time `json:"lastSeen"`
	IP       string    `json:"ip"`  // where it last connected from, empty when not known yet
	MAC      string    `json:"mac"` // empty behind a router or VPN
}

// Offer is the current invitation to pair. Link ends in "#pair=SECRET".
type Offer struct {
	PIN       string    `json:"pin"`
	Link      string    `json:"link"`
	QRPNG     []byte    `json:"qrPng"` // base64 in JSON
	ExpiresAt time.Time `json:"expiresAt"`
}

type Pairing interface {
	Pair(code, deviceName, remoteIP string) (token string, err error) // code is the PIN or link secret
	Verify(token, remoteIP string) (Device, bool)
	Offer() (Offer, error)    // current offer, renewed when expired or used
	NewOffer() (Offer, error) // discards the current offer
	Devices() []Device
	Revoke(id string) error
}

type PlayerStatus string

const (
	PlayerOffline       PlayerStatus = "offline"       // Stremio is not running
	PlayerRestartNeeded PlayerStatus = "restartNeeded" // running without the debug port
	PlayerIdle          PlayerStatus = "idle"
	PlayerPlaying       PlayerStatus = "playing"
	PlayerPaused        PlayerStatus = "paused"
)

// Status is the body of GET /api/status on the PC dashboard.
type Status struct {
	Player        PlayerStatus `json:"player"`
	Title         string       `json:"title"`
	PhonePort     int          `json:"phonePort"`
	DashboardPort int          `json:"dashboardPort"`
	DebugPort     int          `json:"debugPort"`
	Offer         Offer        `json:"offer"`
	Devices       []Device     `json:"devices"`
}

// HTTP bodies on the phone listener. Errors are {"error": "message"}.

type PairRequest struct { // POST /api/pair
	Code string `json:"code"`
	Name string `json:"name"`
}

type PairResponse struct {
	Token string `json:"token"`
}

type PlayRequest struct { // POST /api/play; without StreamKey it calls PlayEpisode
	Title     TitleRef `json:"title,omitzero"` // only with StreamKey; empty for the playing title
	VideoID   string   `json:"videoId"`
	StreamKey string   `json:"streamKey,omitempty"`
}

type KeyRequest struct { // POST /api/key
	Key string `json:"key"`
}

type OpenRequest struct { // POST /api/open
	Restart bool `json:"restart"` // also end a Stremio that was opened without remote control
}

type StepRequest struct { // POST /api/step
	Delta int `json:"delta"`
}
