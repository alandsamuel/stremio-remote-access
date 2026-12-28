// Package cdp talks to the Stremio page over the Chrome DevTools Protocol.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"stremio-remote/internal/contract"
)

const (
	idleTimeout = 30 * time.Second
	// Replies that carry stream lists can be several megabytes.
	readLimit     = 32 << 20
	jsonListLimit = 1 << 20
	httpTimeout   = 2 * time.Second
	stremioOrigin = "https://web.stremio.com"
	objectGroup   = "stremio-remote"
)

// Client is a single on-demand CDP connection to the Stremio page.
type Client struct {
	debugAddr  string
	httpClient *http.Client
	afterFunc  func(time.Duration, func()) stopper
	idleFor    time.Duration
	gate       chan struct{}

	conn     *websocket.Conn
	globalID string
	nextID   int
	idle     stopper
	idleSeq  uint64
	closed   bool
}

type stopper interface {
	Stop() bool
}

type target struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	WSURL string `json:"webSocketDebuggerUrl"`
}

type cdpRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type cdpResponse struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

type remoteObject struct {
	Type     string          `json:"type"`
	ObjectID string          `json:"objectId"`
	Value    json.RawMessage `json:"value"`
}

type evaluateResult struct {
	Result           remoteObject    `json:"result"`
	ExceptionDetails json.RawMessage `json:"exceptionDetails"`
}

type exceptionDetails struct {
	Text      string `json:"text"`
	Exception *struct {
		Description string `json:"description"`
		Value       any    `json:"value"`
	} `json:"exception"`
}

// New returns a client for debugAddr, for example "127.0.0.1:9222".
// The connection opens on the first Eval and closes after 30 s idle.
func New(debugAddr string) *Client {
	c := &Client{
		debugAddr: debugAddr,
		httpClient: &http.Client{
			Timeout: httpTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		afterFunc: func(d time.Duration, f func()) stopper {
			return time.AfterFunc(d, f)
		},
		idleFor: idleTimeout,
		gate:    make(chan struct{}, 1),
	}
	c.gate <- struct{}{}
	return c
}

var (
	_ contract.Evaluator  = (*Client)(nil)
	_ contract.KeyPresser = (*Client)(nil)
)

// Eval runs fn in the Stremio page. arg is sent as CDP data, never spliced into JavaScript.
func (c *Client) Eval(ctx context.Context, fn string, arg, out any) error {
	release, err := c.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()

	sentCall := false
	err = c.evalLocked(ctx, fn, arg, out, &sentCall)
	// Retry only when the page function never ran: dial/lookup/globalThis
	// failed, or callFunctionOn reported a missing context or object.
	// A drop after the call was sent, or "Inspected target navigated",
	// must not run the command again.
	if err != nil && ctx.Err() == nil && shouldRetry(err, sentCall) {
		c.dropConn()
		sentCall = false
		err = c.evalLocked(ctx, fn, arg, out, &sentCall)
	}
	return err
}

// PressKey presses and releases a key in the Stremio page, whether or not its window has the focus.
// It never retries: the page may have received a press that reported an error.
func (c *Client) PressKey(ctx context.Context, key contract.Key) error {
	release, err := c.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := c.ensureConnLocked(ctx); err != nil {
		return err
	}
	down := "rawKeyDown"
	if key.Text != "" {
		down = "keyDown"
	}
	for _, event := range []string{down, "keyUp"} {
		params := map[string]any{"type": event, "key": key.Name, "code": key.Name, "windowsVirtualKeyCode": key.Code}
		if event == "keyDown" {
			params["text"] = key.Text
		}
		if _, err := c.callLocked(ctx, "Input.dispatchKeyEvent", params); err != nil {
			c.dropConn()
			return err
		}
	}
	return nil
}

// acquire waits for the connection. The returned function gives it back and restarts the idle timer.
func (c *Client) acquire(ctx context.Context) (release func(), err error) {
	if err := c.lock(ctx); err != nil {
		return nil, err
	}
	if c.closed {
		c.unlock()
		return nil, errors.New("cdp: client closed")
	}
	c.stopIdleLocked()
	return func() {
		if c.conn != nil {
			c.armIdleLocked()
		}
		c.unlock()
	}, nil
}

// Close drops the current connection. Later Eval calls fail.
func (c *Client) Close() error {
	<-c.gate
	defer c.unlock()
	c.closed = true
	c.stopIdleLocked()
	c.dropConn()
	return nil
}

func (c *Client) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.gate:
		if err := ctx.Err(); err != nil {
			c.unlock()
			return err
		}
		return nil
	}
}

func (c *Client) unlock() {
	c.gate <- struct{}{}
}

func (c *Client) evalLocked(ctx context.Context, fn string, arg, out any, sentCall *bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.ensureConnLocked(ctx); err != nil {
		return err
	}

	objectID, err := c.globalThisLocked(ctx)
	if err != nil {
		c.dropConn()
		return err
	}

	*sentCall = true
	raw, err := c.callLocked(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            objectID,
		"functionDeclaration": "function(arg){return (" + fn + ")(arg);}",
		"arguments":           []map[string]any{{"value": arg}},
		"awaitPromise":        true,
		"returnByValue":       true,
	})
	if err != nil {
		// A failed or cancelled read may leave a late reply on the wire.
		c.dropConn()
		return classifyCallError(err)
	}

	var result evaluateResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("cdp: decode call result: %w", err)
	}
	if len(result.ExceptionDetails) > 0 && string(result.ExceptionDetails) != "null" {
		return jsException(result.ExceptionDetails)
	}
	if out == nil || len(result.Result.Value) == 0 {
		return nil
	}
	if err := json.Unmarshal(result.Result.Value, out); err != nil {
		return fmt.Errorf("cdp: decode return value: %w", err)
	}
	return nil
}

func (c *Client) ensureConnLocked(ctx context.Context) error {
	if c.conn != nil {
		return nil
	}
	addr, err := loopbackHostPort(c.debugAddr)
	if err != nil {
		return err
	}
	wsURL, err := c.pageWSURL(ctx, addr)
	if err != nil {
		return err
	}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.httpClient,
	})
	if err != nil {
		return unavailable(err)
	}
	conn.SetReadLimit(readLimit)
	c.conn = conn
	c.globalID = ""
	c.nextID = 0
	return nil
}

func (c *Client) pageWSURL(ctx context.Context, addr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jsonListURL(addr), nil)
	if err != nil {
		return "", unavailable(err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", unavailable(fmt.Errorf("GET /json: %s", resp.Status))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jsonListLimit))
	if err != nil {
		return "", unavailable(err)
	}
	var targets []target
	if err := json.Unmarshal(body, &targets); err != nil {
		return "", unavailable(err)
	}
	for _, t := range targets {
		if !isStremioPage(t) {
			continue
		}
		if err := loopbackWSURL(t.WSURL); err != nil {
			return "", err
		}
		return t.WSURL, nil
	}
	return "", unavailable(errors.New("no stremio page target"))
}

func isStremioPage(t target) bool {
	if t.Type != "page" || t.WSURL == "" || t.URL == "" {
		return false
	}
	u, err := url.Parse(t.URL)
	if err != nil {
		return false
	}
	return u.Scheme+"://"+u.Host == stremioOrigin
}

func (c *Client) globalThisLocked(ctx context.Context) (string, error) {
	if c.globalID != "" {
		return c.globalID, nil
	}
	raw, err := c.callLocked(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "globalThis",
		"objectGroup":   objectGroup,
		"returnByValue": false,
	})
	if err != nil {
		return "", err
	}
	var result evaluateResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("cdp: decode globalThis: %w", err)
	}
	if result.Result.ObjectID == "" {
		return "", unavailable(errors.New("page has no global object"))
	}
	c.globalID = result.Result.ObjectID
	return c.globalID, nil
}

func (c *Client) callLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	if err := wsjson.Write(ctx, c.conn, cdpRequest{ID: id, Method: method, Params: params}); err != nil {
		return nil, mapConnErr(ctx, err)
	}
	for {
		var msg cdpResponse
		if err := wsjson.Read(ctx, c.conn, &msg); err != nil {
			return nil, mapConnErr(ctx, err)
		}
		if msg.ID != id {
			continue
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			return nil, fmt.Errorf("cdp: %s: %s", method, msg.Error)
		}
		return msg.Result, nil
	}
}

func (c *Client) armIdleLocked() {
	c.idleSeq++
	seq := c.idleSeq
	c.idle = c.afterFunc(c.idleFor, func() {
		<-c.gate
		defer c.unlock()
		if c.idleSeq != seq {
			return
		}
		c.dropConn()
	})
}

func (c *Client) stopIdleLocked() {
	c.idleSeq++
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
}

func (c *Client) dropConn() {
	c.globalID = ""
	if c.conn == nil {
		return
	}
	_ = c.conn.CloseNow()
	c.conn = nil
}

var errStaleHandle = errors.New("cdp: stale page handle")

func shouldRetry(err error, sentCall bool) bool {
	if errors.Is(err, errStaleHandle) {
		return true
	}
	return !sentCall && errors.Is(err, contract.ErrUnavailable)
}

func classifyCallError(err error) error {
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "inspected target navigated") {
		return unavailable(err)
	}
	if strings.Contains(s, "cannot find context") || strings.Contains(s, "cannot find object") {
		return errStaleHandle
	}
	return err
}

func jsException(raw json.RawMessage) error {
	var d exceptionDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("cdp: javascript exception: %s", raw)
	}
	if d.Exception != nil && d.Exception.Description != "" {
		return fmt.Errorf("cdp: javascript exception: %s", d.Exception.Description)
	}
	if d.Text != "" {
		return fmt.Errorf("cdp: javascript exception: %s", d.Text)
	}
	return fmt.Errorf("cdp: javascript exception: %s", raw)
}

func unavailable(err error) error {
	if err == nil {
		return contract.ErrUnavailable
	}
	if errors.Is(err, contract.ErrUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %v", contract.ErrUnavailable, err)
}

func mapConnErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return unavailable(err)
}
