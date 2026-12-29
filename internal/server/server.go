// Package server exposes the phone and dashboard HTTP handlers.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strings"

	"stremio-remote/internal/contract"
)

const (
	maxBodyBytes          = 4 << 10
	dashboardWriteHeader  = "X-Stremio-Remote"
	dashboardWriteValue   = "1"
	contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

type errorBody struct {
	Error string `json:"error"`
}

type phone struct {
	playback contract.Playback
	library  contract.Library
	nav      contract.Navigator
	pair     contract.Pairing
}

type dashboard struct {
	pair   contract.Pairing
	status func(context.Context) contract.Status
	close  func() error
}

// NewPhone serves the LAN phone page and the device-authenticated API. open starts Stremio on the PC.
func NewPhone(p contract.Playback, l contract.Library, nav contract.Navigator, pair contract.Pairing, open func(restart bool) error, assets fs.FS) http.Handler {
	h := &phone{playback: p, library: l, nav: nav, pair: pair}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/pair", h.pairDevice)
	mux.HandleFunc("GET /api/state", h.requireDevice(h.state))
	mux.HandleFunc("POST /api/command", h.requireDevice(h.command))
	mux.HandleFunc("POST /api/open", h.requireDevice(openStremio(open)))
	mux.HandleFunc("POST /api/key", h.requireDevice(h.key))
	mux.HandleFunc("GET /api/search", h.requireDevice(h.search))
	mux.HandleFunc("GET /api/title", h.requireDevice(h.title))
	mux.HandleFunc("POST /api/trailer", h.requireDevice(h.trailer))
	mux.HandleFunc("GET /api/episodes", h.requireDevice(h.episodes))
	mux.HandleFunc("GET /api/streams", h.requireDevice(h.streams))
	mux.HandleFunc("POST /api/play", h.requireDevice(h.play))
	mux.HandleFunc("POST /api/step", h.requireDevice(h.step))
	mux.HandleFunc("/api/", apiNotFound)
	mux.Handle("/", http.FileServerFS(assets))
	return withSecurityHeaders(mux, phonePolicy())
}

// NewDashboard serves the loopback-only PC dashboard. open and closeStremio start and end Stremio on this PC.
func NewDashboard(pair contract.Pairing, status func(context.Context) contract.Status, open func(restart bool) error, closeStremio func() error, assets fs.FS) http.Handler {
	h := &dashboard{pair: pair, status: status, close: closeStremio}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", h.getStatus)
	mux.HandleFunc("POST /api/offer", h.requireWrite(h.newOffer))
	mux.HandleFunc("POST /api/open", h.requireWrite(openStremio(open)))
	mux.HandleFunc("POST /api/close", h.requireWrite(h.closeStremio))
	mux.HandleFunc("DELETE /api/devices/{id}", h.requireWrite(h.revoke))
	mux.HandleFunc("/api/", apiNotFound)
	mux.Handle("/", http.FileServerFS(assets))
	return withSecurityHeaders(requireLoopbackHost(mux), contentSecurityPolicy)
}

func (h *phone) pairDevice(w http.ResponseWriter, r *http.Request) {
	var req contract.PairRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	token, err := h.pair.Pair(req.Code, req.Name, clientIP(r.RemoteAddr))
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.PairResponse{Token: token})
}

func (h *phone) state(w http.ResponseWriter, r *http.Request) {
	state, err := h.playback.State(r.Context())
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (h *phone) command(w http.ResponseWriter, r *http.Request) {
	var cmd contract.Command
	if !decodeJSON(w, r, &cmd) {
		return
	}
	if err := h.playback.Do(r.Context(), cmd); err != nil {
		writeMappedError(w, err)
		return
	}
	writeNoContent(w)
}

func (h *phone) key(w http.ResponseWriter, r *http.Request) {
	var req contract.KeyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := h.nav.Press(r.Context(), req.Key); err != nil {
		writeMappedError(w, err)
		return
	}
	writeNoContent(w)
}

// openStremio is the same on the phone and the dashboard.
func openStremio(open func(restart bool) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req contract.OpenRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		if err := open(req.Restart); err != nil {
			writeMappedError(w, err)
			return
		}
		writeNoContent(w)
	}
}

func (h *phone) search(w http.ResponseWriter, r *http.Request) {
	results, err := h.library.Search(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func (h *phone) title(w http.ResponseWriter, r *http.Request) {
	title, err := h.library.Title(r.Context(), titleRef(r))
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, title)
}

func (h *phone) trailer(w http.ResponseWriter, r *http.Request) {
	var title contract.TitleRef
	if !decodeJSON(w, r, &title) {
		return
	}
	if err := h.library.PlayTrailer(r.Context(), title); err != nil {
		writeMappedError(w, err)
		return
	}
	writeNoContent(w)
}

func titleRef(r *http.Request) contract.TitleRef {
	query := r.URL.Query()
	return contract.TitleRef{Type: query.Get("type"), ID: query.Get("id")}
}

func (h *phone) episodes(w http.ResponseWriter, r *http.Request) {
	series, err := h.library.Episodes(r.Context())
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, series)
}

func (h *phone) streams(w http.ResponseWriter, r *http.Request) {
	videoID := r.URL.Query().Get("video")
	if videoID == "" {
		writeMappedError(w, contract.ErrInvalid)
		return
	}
	list, err := h.library.Streams(r.Context(), titleRef(r), videoID)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *phone) play(w http.ResponseWriter, r *http.Request) {
	var req contract.PlayRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.VideoID == "" {
		writeMappedError(w, contract.ErrInvalid)
		return
	}
	if req.StreamKey != "" {
		if err := h.library.PlayStream(r.Context(), req.Title, req.VideoID, req.StreamKey); err != nil {
			writeMappedError(w, err)
			return
		}
		writeNoContent(w)
		return
	}
	if req.Title != (contract.TitleRef{}) {
		// Only the playing title has a stream to continue with.
		writeMappedError(w, contract.ErrInvalid)
		return
	}
	result, err := h.library.PlayEpisode(r.Context(), req.VideoID)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *phone) step(w http.ResponseWriter, r *http.Request) {
	var req contract.StepRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := h.library.Step(r.Context(), req.Delta)
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *phone) requireDevice(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if _, ok := h.pair.Verify(token, clientIP(r.RemoteAddr)); !ok {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (h *dashboard) getStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.status(r.Context()))
}

func (h *dashboard) newOffer(w http.ResponseWriter, r *http.Request) {
	offer, err := h.pair.NewOffer()
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, offer)
}

func (h *dashboard) revoke(w http.ResponseWriter, r *http.Request) {
	if err := h.pair.Revoke(r.PathValue("id")); err != nil {
		writeMappedError(w, err)
		return
	}
	writeNoContent(w)
}

func (h *dashboard) closeStremio(w http.ResponseWriter, _ *http.Request) {
	if err := h.close(); err != nil {
		writeMappedError(w, err)
		return
	}
	writeNoContent(w)
}

func (h *dashboard) requireWrite(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(dashboardWriteHeader) != dashboardWriteValue {
			writeAPIError(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request too large")
			return false
		}
		writeMappedError(w, contract.ErrInvalid)
		return false
	}
	if dec.More() {
		writeMappedError(w, contract.ErrInvalid)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	setAPIHeaders(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeNoContent(w http.ResponseWriter) {
	setAPIHeaders(w)
	w.WriteHeader(http.StatusNoContent)
}

func writeMappedError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, contract.ErrInvalid):
		writeAPIError(w, http.StatusBadRequest, contract.ErrInvalid.Error())
	case errors.Is(err, contract.ErrUnauthorized):
		writeAPIError(w, http.StatusUnauthorized, contract.ErrUnauthorized.Error())
	case errors.Is(err, contract.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, contract.ErrNotFound.Error())
	case errors.Is(err, contract.ErrRateLimited):
		writeAPIError(w, http.StatusTooManyRequests, contract.ErrRateLimited.Error())
	case errors.Is(err, contract.ErrUnsupported):
		writeAPIError(w, http.StatusNotImplemented, contract.ErrUnsupported.Error())
	case errors.Is(err, contract.ErrRestartNeeded):
		writeAPIError(w, http.StatusConflict, contract.ErrRestartNeeded.Error())
	case errors.Is(err, contract.ErrUnavailable):
		writeAPIError(w, http.StatusServiceUnavailable, contract.ErrUnavailable.Error())
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody{Error: message})
}

func apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeAPIError(w, http.StatusNotFound, "not found")
}

func setAPIHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// phonePolicy also lets the phone page show posters.
func phonePolicy() string {
	const images = "img-src 'self'"
	return strings.Replace(contentSecurityPolicy, images, images+" https://"+strings.Join(contract.PosterHosts, " https://"), 1)
}

func withSecurityHeaders(next http.Handler, policy string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", policy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func requireLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			writeAPIError(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	} else {
		host = strings.TrimPrefix(strings.TrimSuffix(hostport, "]"), "[")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func bearerToken(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
