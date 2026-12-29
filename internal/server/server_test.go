package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"stremio-remote/internal/contract"
)

func TestPhoneRoutesAndStatusCodes(t *testing.T) {
	t.Parallel()

	playback := &fakePlayback{state: contract.State{Active: true, Title: "Pilot", Volume: 100}}
	library := &fakeLibrary{
		series: contract.Series{Title: "Example Show", HasNext: true},
		streams: contract.StreamList{
			VideoID: "tt0000001:1:1",
			Addons:  []contract.AddonStreams{{Addon: "Addon A", Status: contract.AddonReady}},
		},
		playEpisode: contract.PlayResult{Outcome: contract.PlayNeedsStream, VideoID: "tt0000001:1:2"},
		stepResult:  contract.PlayResult{Outcome: contract.PlayStarted, VideoID: "tt0000001:1:2"},
	}
	pair := newFakePairing()
	handler := NewPhone(playback, library, &fakeNavigator{}, pair, noOpen, testAssets())

	t.Run("GET / serves the phone page", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "phone") {
			t.Fatalf("body = %q, want phone page", rec.Body.String())
		}
	})

	t.Run("GET asset", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/app.js", "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("POST /api/pair", func(t *testing.T) {
		rec := doPhone(handler, http.MethodPost, "/api/pair", "", jsonBody(contract.PairRequest{Code: "123456", Name: "Pixel"}))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.PairResponse
		decodeBody(t, rec, &got)
		if got.Token != "good-token" {
			t.Fatalf("token = %q", got.Token)
		}
		if pair.lastCode != "123456" || pair.lastName != "Pixel" {
			t.Fatalf("pair args = %q %q", pair.lastCode, pair.lastName)
		}
		assertAPIHeaders(t, rec)
	})

	t.Run("GET /api/state", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/api/state", "good-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.State
		decodeBody(t, rec, &got)
		if got.Title != "Pilot" {
			t.Fatalf("title = %q", got.Title)
		}
		assertAPIHeaders(t, rec)
	})

	t.Run("POST /api/command", func(t *testing.T) {
		rec := doPhone(handler, http.MethodPost, "/api/command", "good-token", jsonBody(contract.Command{Name: "pause", Value: json.RawMessage("true")}))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if playback.lastCmd.Name != "pause" {
			t.Fatalf("command = %q", playback.lastCmd.Name)
		}
		assertAPIHeaders(t, rec)
	})

	t.Run("GET /api/episodes", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/api/episodes", "good-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.Series
		decodeBody(t, rec, &got)
		if got.Title != "Example Show" {
			t.Fatalf("title = %q", got.Title)
		}
	})

	t.Run("GET /api/streams", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/api/streams?video=tt0000001:1:1", "good-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.StreamList
		decodeBody(t, rec, &got)
		if got.VideoID != "tt0000001:1:1" || library.lastVideo != "tt0000001:1:1" {
			t.Fatalf("video = %q last = %q", got.VideoID, library.lastVideo)
		}
	})

	t.Run("POST /api/play with stream key", func(t *testing.T) {
		rec := doPhone(handler, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{VideoID: "tt0000001:1:1", StreamKey: "k1"}))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if library.lastKey != "k1" {
			t.Fatalf("stream key = %q", library.lastKey)
		}
	})

	t.Run("POST /api/play without stream key", func(t *testing.T) {
		rec := doPhone(handler, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{VideoID: "tt0000001:1:2"}))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.PlayResult
		decodeBody(t, rec, &got)
		if got.Outcome != contract.PlayNeedsStream {
			t.Fatalf("outcome = %q", got.Outcome)
		}
	})

	t.Run("POST /api/step", func(t *testing.T) {
		rec := doPhone(handler, http.MethodPost, "/api/step", "good-token", jsonBody(contract.StepRequest{Delta: 1}))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.PlayResult
		decodeBody(t, rec, &got)
		if got.Outcome != contract.PlayStarted || library.lastDelta != 1 {
			t.Fatalf("result = %+v delta = %d", got, library.lastDelta)
		}
	})
}

func TestPhoneTokenChecks(t *testing.T) {
	t.Parallel()

	pair := newFakePairing()
	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, pair, noOpen, testAssets())

	t.Run("missing token", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/api/state", "", nil)
		assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("wrong token", func(t *testing.T) {
		rec := doPhone(handler, http.MethodGet, "/api/state", "wrong-token", nil)
		assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	})

	t.Run("revoked token", func(t *testing.T) {
		ok := doPhone(handler, http.MethodGet, "/api/state", "good-token", nil)
		if ok.Code != http.StatusOK {
			t.Fatalf("before revoke status = %d", ok.Code)
		}
		if err := pair.Revoke("dev-1"); err != nil {
			t.Fatal(err)
		}
		rec := doPhone(handler, http.MethodGet, "/api/state", "good-token", nil)
		assertError(t, rec, http.StatusUnauthorized, "unauthorized")
	})
}

func TestAdminRoutesMissingOnPhone(t *testing.T) {
	t.Parallel()

	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/status"},
		{http.MethodPost, "/api/offer"},
		{http.MethodDelete, "/api/devices/dev-1"},
	}
	for _, tc := range cases {
		rec := doPhone(handler, tc.method, tc.path, "good-token", nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s status = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
}

func TestPhoneUsesRemoteAddrNotForwardedHeaders(t *testing.T) {
	t.Parallel()

	pair := newFakePairing()
	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, pair, noOpen, testAssets())
	req := httptest.NewRequest(http.MethodPost, "/api/pair", jsonBody(contract.PairRequest{Code: "123456", Name: "Pixel"}))
	req.RemoteAddr = "192.168.0.44:54321"
	req.Header.Set("X-Forwarded-For", "8.8.8.8")
	req.Header.Set("X-Real-IP", "1.1.1.1")
	req.Host = "192.168.0.10:8090"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if pair.lastIP != "192.168.0.44" {
		t.Fatalf("pair IP = %q, want RemoteAddr host", pair.lastIP)
	}
}

func TestPhoneLANHostAllowed(t *testing.T) {
	t.Parallel()

	handler := NewPhone(&fakePlayback{state: contract.State{Title: "Pilot"}}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Host = "192.168.0.10:8090"
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestDashboardRoutesAndStatusCodes(t *testing.T) {
	t.Parallel()

	pair := newFakePairing()
	status := contract.Status{
		Player:        contract.PlayerPlaying,
		Title:         "Pilot",
		PhonePort:     8090,
		DashboardPort: 8091,
		DebugPort:     9222,
		Offer:         pair.offer,
		Devices:       pair.devices,
	}
	handler := NewDashboard(pair, func(context.Context) contract.Status { return status }, noOpen, noClose, testAssets())

	t.Run("GET / serves the dashboard page", func(t *testing.T) {
		rec := doDashboard(handler, http.MethodGet, "/", false, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "phone") {
			t.Fatalf("body = %q", rec.Body.String())
		}
	})

	t.Run("GET /api/status", func(t *testing.T) {
		rec := doDashboard(handler, http.MethodGet, "/api/status", false, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.Status
		decodeBody(t, rec, &got)
		if got.Title != "Pilot" || got.PhonePort != 8090 {
			t.Fatalf("status body = %+v", got)
		}
		assertAPIHeaders(t, rec)
	})

	t.Run("POST /api/offer", func(t *testing.T) {
		rec := doDashboard(handler, http.MethodPost, "/api/offer", true, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var got contract.Offer
		decodeBody(t, rec, &got)
		if got.PIN != "654321" {
			t.Fatalf("pin = %q", got.PIN)
		}
	})

	t.Run("DELETE /api/devices/{id}", func(t *testing.T) {
		rec := doDashboard(handler, http.MethodDelete, "/api/devices/dev-1", true, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if pair.lastRevoke != "dev-1" {
			t.Fatalf("revoked = %q", pair.lastRevoke)
		}
	})
}

func TestDashboardForeignHost(t *testing.T) {
	t.Parallel()

	handler := NewDashboard(newFakePairing(), func(context.Context) contract.Status { return contract.Status{} }, noOpen, noClose, testAssets())
	for _, host := range []string{"evil.example:8091", "192.168.0.10:8091", "example.com"} {
		req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("Host %q status = %d, want 403", host, rec.Code)
		}
	}
}

func TestDashboardLoopbackHosts(t *testing.T) {
	t.Parallel()

	handler := NewDashboard(newFakePairing(), func(context.Context) contract.Status { return contract.Status{Title: "ok"} }, noOpen, noClose, testAssets())
	for _, host := range []string{"127.0.0.1:8091", "localhost:8091", "[::1]:8091", "127.0.0.1"} {
		req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("Host %q status = %d, want 200", host, rec.Code)
		}
	}
}

func TestDashboardWriteHeaderRequired(t *testing.T) {
	t.Parallel()

	handler := NewDashboard(newFakePairing(), func(context.Context) contract.Status { return contract.Status{} }, noOpen, noClose, testAssets())
	rec := doDashboard(handler, http.MethodPost, "/api/offer", false, nil)
	assertError(t, rec, http.StatusForbidden, "forbidden")

	rec = doDashboard(handler, http.MethodDelete, "/api/devices/dev-1", false, nil)
	assertError(t, rec, http.StatusForbidden, "forbidden")
}

func TestOversizedBody(t *testing.T) {
	t.Parallel()

	phone := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	long := strings.Repeat("a", maxBodyBytes)
	pairBody := []byte(`{"code":"` + long + `","name":"Pixel"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewReader(pairBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	phone.ServeHTTP(rec, req)
	assertError(t, rec, http.StatusRequestEntityTooLarge, "request too large")

	cmdBody := []byte(`{"name":"pause","value":"` + long + `"}`)
	authed := httptest.NewRequest(http.MethodPost, "/api/command", bytes.NewReader(cmdBody))
	authed.Header.Set("Authorization", "Bearer good-token")
	rec = httptest.NewRecorder()
	phone.ServeHTTP(rec, authed)
	assertError(t, rec, http.StatusRequestEntityTooLarge, "request too large")
}

func TestUnknownJSONFieldsRejected(t *testing.T) {
	t.Parallel()

	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	rec := doPhone(handler, http.MethodPost, "/api/pair", "", strings.NewReader(`{"code":"123456","name":"Pixel","extra":true}`))
	assertError(t, rec, http.StatusBadRequest, contract.ErrInvalid.Error())
}

func TestErrorMapping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		err    error
		status int
		msg    string
	}{
		{contract.ErrInvalid, http.StatusBadRequest, contract.ErrInvalid.Error()},
		{contract.ErrUnauthorized, http.StatusUnauthorized, contract.ErrUnauthorized.Error()},
		{contract.ErrNotFound, http.StatusNotFound, contract.ErrNotFound.Error()},
		{contract.ErrRateLimited, http.StatusTooManyRequests, contract.ErrRateLimited.Error()},
		{contract.ErrUnsupported, http.StatusNotImplemented, contract.ErrUnsupported.Error()},
		{contract.ErrRestartNeeded, http.StatusConflict, contract.ErrRestartNeeded.Error()},
		{contract.ErrUnavailable, http.StatusServiceUnavailable, contract.ErrUnavailable.Error()},
		{errInternal, http.StatusInternalServerError, "internal error"},
	}

	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			playback := &fakePlayback{stateErr: tc.err, doErr: tc.err}
			library := &fakeLibrary{seriesErr: tc.err, streamsErr: tc.err, playStreamErr: tc.err, playEpisodeErr: tc.err, stepErr: tc.err, browseErr: tc.err}
			pair := newFakePairing()
			pair.pairErr = tc.err
			pair.newOfferErr = tc.err
			pair.revokeErr = tc.err
			phone := NewPhone(playback, library, &fakeNavigator{err: tc.err}, pair, func(bool) error { return tc.err }, testAssets())
			dash := NewDashboard(pair, func(context.Context) contract.Status { return contract.Status{} }, func(bool) error { return tc.err }, func() error { return tc.err }, testAssets())

			assertError(t, doPhone(phone, http.MethodPost, "/api/pair", "", jsonBody(contract.PairRequest{Code: "1", Name: "n"})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodGet, "/api/state", "good-token", nil), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/command", "good-token", jsonBody(contract.Command{Name: "pause", Value: json.RawMessage("true")})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/open", "good-token", jsonBody(contract.OpenRequest{})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/key", "good-token", jsonBody(contract.KeyRequest{Key: "up"})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodGet, "/api/search?q=x", "good-token", nil), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/trailer", "good-token", jsonBody(contract.TitleRef{Type: "movie", ID: "tt1"})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodGet, "/api/title?type=movie&id=tt1", "good-token", nil), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodGet, "/api/episodes", "good-token", nil), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodGet, "/api/streams?video=v1", "good-token", nil), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{VideoID: "v1", StreamKey: "k"})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{VideoID: "v1"})), tc.status, tc.msg)
			assertError(t, doPhone(phone, http.MethodPost, "/api/step", "good-token", jsonBody(contract.StepRequest{Delta: 1})), tc.status, tc.msg)
			assertError(t, doDashboard(dash, http.MethodPost, "/api/offer", true, nil), tc.status, tc.msg)
			assertError(t, doDashboard(dash, http.MethodPost, "/api/open", true, jsonBody(contract.OpenRequest{})), tc.status, tc.msg)
			assertError(t, doDashboard(dash, http.MethodPost, "/api/close", true, nil), tc.status, tc.msg)
			assertError(t, doDashboard(dash, http.MethodDelete, "/api/devices/dev-1", true, nil), tc.status, tc.msg)

			if tc.status == http.StatusInternalServerError {
				rec := doPhone(phone, http.MethodGet, "/api/state", "good-token", nil)
				if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "exploded") {
					t.Fatalf("500 leaked internal details: %s", rec.Body.String())
				}
			}
		})
	}
}

func TestBrowsingRoutes(t *testing.T) {
	t.Parallel()
	ref := contract.TitleRef{Type: "series", ID: "kitsu:12"}
	library := &fakeLibrary{
		results: contract.SearchResults{Groups: []contract.SearchGroup{{Items: []contract.SearchItem{{TitleRef: ref, Name: "One Piece"}}}}},
		title:   contract.Title{Name: "One Piece"},
	}
	nav := &fakeNavigator{}
	handler := NewPhone(&fakePlayback{}, library, nav, newFakePairing(), noOpen, testAssets())

	rec := doPhone(handler, http.MethodGet, "/api/search?q=one+piece", "good-token", nil)
	if rec.Code != http.StatusOK || library.lastQuery != "one piece" || !strings.Contains(rec.Body.String(), `"type":"series","id":"kitsu:12"`) {
		t.Fatalf("search: %d %q %s", rec.Code, library.lastQuery, rec.Body)
	}
	rec = doPhone(handler, http.MethodGet, "/api/title?type=series&id=kitsu:12", "good-token", nil)
	if rec.Code != http.StatusOK || library.lastTitle != ref {
		t.Fatalf("title: %d %+v", rec.Code, library.lastTitle)
	}

	library.lastTitle = contract.TitleRef{}
	doPhone(handler, http.MethodGet, "/api/streams?video=v1&type=series&id=kitsu:12", "good-token", nil)
	if library.lastTitle != ref {
		t.Fatalf("streams title: %+v", library.lastTitle)
	}
	library.lastTitle = contract.TitleRef{}
	rec = doPhone(handler, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{Title: ref, VideoID: "v1", StreamKey: "k"}))
	if rec.Code != http.StatusNoContent || library.lastTitle != ref {
		t.Fatalf("play: %d %+v", rec.Code, library.lastTitle)
	}
	rec = doPhone(handler, http.MethodPost, "/api/play", "good-token", jsonBody(contract.PlayRequest{Title: ref, VideoID: "v1"}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("play without a stream: %d", rec.Code)
	}

	library.lastTitle = contract.TitleRef{}
	rec = doPhone(handler, http.MethodPost, "/api/trailer", "good-token", jsonBody(ref))
	if rec.Code != http.StatusNoContent || library.lastTitle != ref {
		t.Fatalf("trailer: %d %+v", rec.Code, library.lastTitle)
	}
	if rec := doPhone(handler, http.MethodPost, "/api/trailer", "", jsonBody(ref)); rec.Code != http.StatusUnauthorized {
		t.Errorf("trailer without a token: %d", rec.Code)
	}
	if rec := doPhone(handler, http.MethodPost, "/api/trailer", "good-token", strings.NewReader("[]")); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed trailer: %d", rec.Code)
	}

	rec = doPhone(handler, http.MethodPost, "/api/key", "good-token", jsonBody(contract.KeyRequest{Key: "down"}))
	if rec.Code != http.StatusNoContent || nav.lastKey != "down" {
		t.Fatalf("key: %d %q", rec.Code, nav.lastKey)
	}
	for _, path := range []string{"/api/search?q=x", "/api/title?type=a&id=b"} {
		if rec := doPhone(handler, http.MethodGet, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", path, rec.Code)
		}
	}
	if rec := doPhone(handler, http.MethodPost, "/api/key", "good-token", strings.NewReader(`{"key":1}`)); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed key: %d", rec.Code)
	}
	nav.lastKey = ""
	if rec := doPhone(handler, http.MethodPost, "/api/key", "", jsonBody(contract.KeyRequest{Key: "up"})); rec.Code != http.StatusUnauthorized || nav.lastKey != "" {
		t.Errorf("key without a token: %d", rec.Code)
	}
}

func TestOpenStremio(t *testing.T) {
	t.Parallel()
	var calls []bool
	open := func(restart bool) error { calls = append(calls, restart); return nil }
	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), open, testAssets())

	if rec := doPhone(handler, http.MethodPost, "/api/open", "", jsonBody(contract.OpenRequest{Restart: true})); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a token: %d", rec.Code)
	}
	if rec := doPhone(handler, http.MethodPost, "/api/open", "good-token", strings.NewReader(`{"restart":"yes"}`)); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed: %d", rec.Code)
	}
	if len(calls) != 0 {
		t.Fatalf("opened for a refused request: %v", calls)
	}
	for _, restart := range []bool{false, true} {
		rec := doPhone(handler, http.MethodPost, "/api/open", "good-token", jsonBody(contract.OpenRequest{Restart: restart}))
		if rec.Code != http.StatusNoContent || calls[len(calls)-1] != restart {
			t.Errorf("restart=%v: %d %v", restart, rec.Code, calls)
		}
	}
}

func TestDashboardOpensAndClosesStremio(t *testing.T) {
	t.Parallel()
	var calls []string
	open := func(restart bool) error { calls = append(calls, fmt.Sprintf("open %v", restart)); return nil }
	closeStremio := func() error { calls = append(calls, "close"); return nil }
	status := func(context.Context) contract.Status { return contract.Status{} }
	dash := NewDashboard(newFakePairing(), status, open, closeStremio, testAssets())

	for _, path := range []string{"/api/open", "/api/close"} {
		if rec := doDashboard(dash, http.MethodPost, path, false, jsonBody(contract.OpenRequest{})); rec.Code != http.StatusForbidden {
			t.Errorf("%s from another site: %d", path, rec.Code)
		}
	}
	doDashboard(dash, http.MethodPost, "/api/open", true, jsonBody(contract.OpenRequest{Restart: true}))
	doDashboard(dash, http.MethodPost, "/api/close", true, nil)
	if got := strings.Join(calls, ","); got != "open true,close" {
		t.Fatalf("calls = %s", got)
	}
	phone := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	if rec := doPhone(phone, http.MethodPost, "/api/close", "good-token", nil); rec.Code != http.StatusNotFound {
		t.Errorf("close on the phone port: %d", rec.Code)
	}
}

func TestSecurityHeadersAndNoCORS(t *testing.T) {
	t.Parallel()

	phone := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	dash := NewDashboard(newFakePairing(), func(context.Context) contract.Status { return contract.Status{} }, noOpen, noClose, testAssets())

	page := doPhone(phone, http.MethodGet, "/", "", nil)
	assertPageHeaders(t, page)

	api := doPhone(phone, http.MethodGet, "/api/state", "good-token", nil)
	assertPageHeaders(t, api)
	assertAPIHeaders(t, api)

	dashPage := doDashboard(dash, http.MethodGet, "/", false, nil)
	assertPageHeaders(t, dashPage)

	if page.Header().Get("Access-Control-Allow-Origin") != "" || api.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS header must not be set")
	}
}

func TestMissingStreamsVideoIsInvalid(t *testing.T) {
	t.Parallel()

	handler := NewPhone(&fakePlayback{}, &fakeLibrary{}, &fakeNavigator{}, newFakePairing(), noOpen, testAssets())
	rec := doPhone(handler, http.MethodGet, "/api/streams", "good-token", nil)
	assertError(t, rec, http.StatusBadRequest, contract.ErrInvalid.Error())
}

func TestDashboardRevokeNotFound(t *testing.T) {
	t.Parallel()

	handler := NewDashboard(newFakePairing(), func(context.Context) contract.Status { return contract.Status{} }, noOpen, noClose, testAssets())
	rec := doDashboard(handler, http.MethodDelete, "/api/devices/missing", true, nil)
	assertError(t, rec, http.StatusNotFound, contract.ErrNotFound.Error())
}

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte("<html>phone</html>"), ModTime: time.Unix(0, 0)},
		"app.js":     {Data: []byte("console.log(1)"), ModTime: time.Unix(0, 0)},
	}
}

func doPhone(handler http.Handler, method, path, token string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.Host = "192.168.0.10:8090"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func doDashboard(handler http.Handler, method, path string, write bool, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.Host = "127.0.0.1:8091"
	if write {
		req.Header.Set(dashboardWriteHeader, dashboardWriteValue)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func jsonBody(v any) io.Reader {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return bytes.NewReader(b)
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, msg string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d body = %s", rec.Code, status, rec.Body.String())
	}
	var got errorBody
	decodeBody(t, rec, &got)
	if got.Error != msg {
		t.Fatalf("error = %q, want %q", got.Error, msg)
	}
}

func assertAPIHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing Referrer-Policy")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing Cache-Control no-store")
	}
}

func assertPageHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	// Known poster hosts are the only external source, and only for images.
	csp := rec.Header().Get("Content-Security-Policy")
	csp = strings.Replace(csp, "img-src 'self' https://"+strings.Join(contract.PosterHosts, " https://"), "img-src 'self'", 1)
	if csp == "" {
		t.Fatal("missing CSP")
	}
	for _, want := range []string{"script-src 'self'", "style-src 'self'", "img-src 'self' data: blob:", "default-src 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP %q missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "http:") || strings.Contains(csp, "https:") || strings.Contains(csp, "*") {
		t.Fatalf("CSP allows external sources: %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing Referrer-Policy")
	}
}
