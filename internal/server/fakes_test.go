package server

import (
	"context"
	"errors"
	"sync"

	"stremio-remote/internal/contract"
)

type fakePlayback struct {
	state    contract.State
	stateErr error
	doErr    error
	lastCmd  contract.Command
}

func (f *fakePlayback) State(context.Context) (contract.State, error) {
	return f.state, f.stateErr
}

func (f *fakePlayback) Do(_ context.Context, cmd contract.Command) error {
	f.lastCmd = cmd
	return f.doErr
}

type fakeLibrary struct {
	series         contract.Series
	seriesErr      error
	streams        contract.StreamList
	streamsErr     error
	playStreamErr  error
	playEpisode    contract.PlayResult
	playEpisodeErr error
	stepResult     contract.PlayResult
	stepErr        error
	results        contract.SearchResults
	title          contract.Title
	browseErr      error
	lastQuery      string
	lastTitle      contract.TitleRef
	lastVideo      string
	lastKey        string
	lastDelta      int
}

func (f *fakeLibrary) Search(_ context.Context, query string) (contract.SearchResults, error) {
	f.lastQuery = query
	return f.results, f.browseErr
}

func (f *fakeLibrary) Title(_ context.Context, title contract.TitleRef) (contract.Title, error) {
	f.lastTitle = title
	return f.title, f.browseErr
}

func (f *fakeLibrary) PlayTrailer(_ context.Context, title contract.TitleRef) error {
	f.lastTitle = title
	return f.browseErr
}

func (f *fakeLibrary) Episodes(context.Context) (contract.Series, error) {
	return f.series, f.seriesErr
}

func (f *fakeLibrary) Streams(_ context.Context, title contract.TitleRef, videoID string) (contract.StreamList, error) {
	f.lastTitle = title
	f.lastVideo = videoID
	return f.streams, f.streamsErr
}

func (f *fakeLibrary) PlayStream(_ context.Context, title contract.TitleRef, videoID, streamKey string) error {
	f.lastTitle = title
	f.lastVideo = videoID
	f.lastKey = streamKey
	return f.playStreamErr
}

func (f *fakeLibrary) PlayEpisode(_ context.Context, videoID string) (contract.PlayResult, error) {
	f.lastVideo = videoID
	return f.playEpisode, f.playEpisodeErr
}

func (f *fakeLibrary) Step(_ context.Context, delta int) (contract.PlayResult, error) {
	f.lastDelta = delta
	return f.stepResult, f.stepErr
}

type fakeNavigator struct {
	err     error
	lastKey string
}

func (f *fakeNavigator) Press(_ context.Context, key string) error {
	f.lastKey = key
	return f.err
}

type fakePairing struct {
	mu          sync.Mutex
	token       string
	device      contract.Device
	pairErr     error
	offer       contract.Offer
	offerErr    error
	newOffer    contract.Offer
	newOfferErr error
	devices     []contract.Device
	revokeErr   error
	revoked     map[string]bool
	lastCode    string
	lastName    string
	lastIP      string
	lastRevoke  string
}

func newFakePairing() *fakePairing {
	return &fakePairing{
		token: "good-token",
		device: contract.Device{
			ID:   "dev-1",
			Name: "Phone",
		},
		offer: contract.Offer{
			PIN:  "123456",
			Link: "http://192.168.0.10:8090/#pair=secret",
		},
		newOffer: contract.Offer{
			PIN:  "654321",
			Link: "http://192.168.0.10:8090/#pair=next",
		},
		devices: []contract.Device{{ID: "dev-1", Name: "Phone"}},
		revoked: map[string]bool{},
	}
}

func (f *fakePairing) Pair(code, deviceName, remoteIP string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCode = code
	f.lastName = deviceName
	f.lastIP = remoteIP
	if f.pairErr != nil {
		return "", f.pairErr
	}
	return f.token, nil
}

func (f *fakePairing) Verify(token, _ string) (contract.Device, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token != f.token || f.revoked[f.device.ID] {
		return contract.Device{}, false
	}
	return f.device, true
}

func (f *fakePairing) Offer() (contract.Offer, error) {
	return f.offer, f.offerErr
}

func (f *fakePairing) NewOffer() (contract.Offer, error) {
	if f.newOfferErr != nil {
		return contract.Offer{}, f.newOfferErr
	}
	return f.newOffer, nil
}

func (f *fakePairing) Devices() []contract.Device {
	return f.devices
}

func (f *fakePairing) Revoke(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastRevoke = id
	if f.revokeErr != nil {
		return f.revokeErr
	}
	if id != f.device.ID {
		return contract.ErrNotFound
	}
	f.revoked[id] = true
	return nil
}

func noOpen(bool) error { return nil }

func noClose() error { return nil }

var errInternal = errors.New("secret database exploded")
