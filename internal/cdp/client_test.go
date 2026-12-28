package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"stremio-remote/internal/contract"
)

const echoFn = `async (arg) => arg`

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	clock   *fakeClock
	when    time.Time
	fn      func()
	stopped bool
}

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	if t.stopped {
		return false
	}
	t.stopped = true
	return true
}

func (c *fakeClock) AfterFunc(d time.Duration, fn func()) stopper {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &fakeTimer{clock: c, when: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, tm)
	return tm
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var fire []func()
	keep := c.timers[:0]
	for _, tm := range c.timers {
		if tm.stopped {
			continue
		}
		if !tm.when.After(c.now) {
			tm.stopped = true
			fire = append(fire, tm.fn)
			continue
		}
		keep = append(keep, tm)
	}
	c.timers = keep
	c.mu.Unlock()
	for _, fn := range fire {
		fn()
	}
}

type fakeCDP struct {
	mu sync.Mutex

	targets []map[string]any

	dialPath      string
	conns         atomic.Int32
	globalEvals   atomic.Int32
	callCount     atomic.Int32
	runCount      atomic.Int32
	lastCall      map[string]any
	hang          bool
	dropAfterCall bool
	jsException   bool
	callErrors    []string
	keyEvents     []string
	rejectKeys    bool
	closeSlow     bool
}

func newFakeCDP(t *testing.T, targets []map[string]any) (*fakeCDP, *Client, string) {
	t.Helper()
	f := &fakeCDP{targets: targets}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "9222" {
		t.Fatalf("fake server must not use port 9222, got %s", addr)
	}
	if f.targets == nil {
		ws := "ws://" + addr + "/devtools/page/stremio"
		f.targets = []map[string]any{
			{"type": "page", "url": "about:blank", "webSocketDebuggerUrl": "ws://" + addr + "/devtools/page/blank"},
			{"type": "page", "url": "https://web.stremio.com/#/", "webSocketDebuggerUrl": ws},
		}
	} else {
		for i, tg := range f.targets {
			if u, ok := tg["webSocketDebuggerUrl"].(string); ok && strings.HasPrefix(u, "/") {
				f.targets[i]["webSocketDebuggerUrl"] = "ws://" + addr + u
			}
		}
	}
	c := New(addr)
	t.Cleanup(func() { _ = c.Close() })
	return f, c, addr
}

func (f *fakeCDP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/json" {
		f.mu.Lock()
		targets := f.targets
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(targets)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	f.conns.Add(1)
	f.mu.Lock()
	f.dialPath = r.URL.Path
	hang := f.hang
	drop := f.dropAfterCall
	slow := f.closeSlow
	f.mu.Unlock()
	defer conn.CloseNow()
	conn.SetReadLimit(-1)

	ctx := r.Context()
	if slow {
		ctx = context.Background()
	}
	for {
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := wsjson.Read(ctx, conn, &req); err != nil {
			return
		}
		if hang {
			<-ctx.Done()
			return
		}
		switch req.Method {
		case "Runtime.evaluate":
			f.globalEvals.Add(1)
			_ = wsjson.Write(ctx, conn, map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"result": map[string]any{"type": "object", "objectId": "global-1"},
				},
			})
		case "Input.dispatchKeyEvent":
			f.mu.Lock()
			f.keyEvents = append(f.keyEvents, fmt.Sprint(req.Params["type"], " ", req.Params["key"], " ", req.Params["windowsVirtualKeyCode"], " ", req.Params["text"]))
			f.mu.Unlock()
			reply := map[string]any{"id": req.ID, "result": map[string]any{}}
			if f.rejectKeys {
				reply = map[string]any{"id": req.ID, "error": map[string]any{"message": "rejected"}}
			}
			_ = wsjson.Write(ctx, conn, reply)
		case "Runtime.callFunctionOn":
			f.callCount.Add(1)
			f.mu.Lock()
			f.lastCall = req.Params
			jsExc := f.jsException
			var callErr string
			if len(f.callErrors) > 0 {
				callErr = f.callErrors[0]
				f.callErrors = f.callErrors[1:]
			}
			dropNow := drop
			f.mu.Unlock()
			if dropNow {
				_ = conn.CloseNow()
				return
			}
			if callErr != "" {
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id":    req.ID,
					"error": map[string]any{"code": -32000, "message": callErr},
				})
				continue
			}
			if jsExc {
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"result": map[string]any{"type": "object"},
						"exceptionDetails": map[string]any{
							"text": "Uncaught",
							"exception": map[string]any{
								"description": "Error: boom",
							},
						},
					},
				})
				continue
			}
			f.runCount.Add(1)
			var value any
			if args, ok := req.Params["arguments"].([]any); ok && len(args) > 0 {
				if m, ok := args[0].(map[string]any); ok {
					value = m["value"]
				}
			}
			_ = wsjson.Write(ctx, conn, map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"result": map[string]any{"type": "object", "value": value},
				},
			})
		default:
			_ = wsjson.Write(ctx, conn, map[string]any{
				"id":    req.ID,
				"error": map[string]any{"message": "unknown method"},
			})
		}
	}
}

func TestTargetChoiceSkipsBlankPage(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	var out any
	if err := c.Eval(context.Background(), echoFn, map[string]any{"ok": true}, &out); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	path := f.dialPath
	f.mu.Unlock()
	if path != "/devtools/page/stremio" {
		t.Fatalf("dialed %q, want stremio page", path)
	}
}

func TestJSException(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	f.jsException = true
	err := c.Eval(context.Background(), echoFn, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("got %v, want javascript exception", err)
	}
	if errors.Is(err, contract.ErrUnavailable) {
		t.Fatal("JS exception must not look like a connection failure")
	}
}

func TestHostileStringsStayData(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	hostile := `"); process.exit(1); //`
	var out any
	if err := c.Eval(context.Background(), echoFn, map[string]any{"q": hostile}, &out); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	params := f.lastCall
	f.mu.Unlock()
	decl, _ := params["functionDeclaration"].(string)
	if strings.Contains(decl, hostile) {
		t.Fatal("hostile string was spliced into JavaScript")
	}
	raw, _ := json.Marshal(params["arguments"])
	if !strings.Contains(string(raw), "process.exit") {
		t.Fatalf("hostile string missing from CDP arguments: %s", raw)
	}
	got, _ := out.(map[string]any)
	if got["q"] != hostile {
		t.Fatalf("echoed %#v", out)
	}
}

func TestReconnectAfterRestart(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	c.dropConn()
	if err := c.Eval(context.Background(), echoFn, 2, nil); err != nil {
		t.Fatal(err)
	}
	if f.conns.Load() != 2 {
		t.Fatalf("connections = %d, want 2", f.conns.Load())
	}
}

func TestIdleClose(t *testing.T) {
	_, c, _ := newFakeCDP(t, nil)
	clock := &fakeClock{now: time.Unix(0, 0)}
	c.afterFunc = clock.AfterFunc
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	if c.conn == nil {
		t.Fatal("expected open connection")
	}
	clock.Advance(idleTimeout)
	if c.conn != nil {
		t.Fatal("connection still open after idle timeout")
	}
}

func TestTimeout(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	f.hang = true
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := c.Eval(ctx, echoFn, nil, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
	if c.conn != nil {
		t.Fatal("connection reused after cancelled read")
	}
}

func TestRejectNonLoopback(t *testing.T) {
	c := New("8.8.8.8:9222")
	err := c.Eval(context.Background(), echoFn, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("got %v, want loopback rejection", err)
	}
}

func TestStaleHandleRetriedOnce(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	runs := f.runCount.Load()
	f.mu.Lock()
	f.callErrors = []string{"Cannot find object with given id"}
	f.mu.Unlock()
	if err := c.Eval(context.Background(), echoFn, 2, nil); err != nil {
		t.Fatal(err)
	}
	if f.runCount.Load() != runs+1 {
		t.Fatalf("runCount = %d, want %d", f.runCount.Load(), runs+1)
	}
	if f.conns.Load() != 2 {
		t.Fatalf("connections = %d, want 2", f.conns.Load())
	}
}

func TestNavigationErrorNotRetried(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	calls := f.callCount.Load()
	f.mu.Lock()
	f.callErrors = []string{"Inspected target navigated or closed"}
	f.mu.Unlock()
	err := c.Eval(context.Background(), echoFn, 2, nil)
	if !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
	if f.callCount.Load() != calls+1 {
		t.Fatalf("callCount = %d, want %d", f.callCount.Load(), calls+1)
	}
}

func TestDropAfterCallNotRetried(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	f.dropAfterCall = true
	err := c.Eval(context.Background(), echoFn, 1, nil)
	if !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
	if f.callCount.Load() != 1 {
		t.Fatalf("callCount = %d, want 1", f.callCount.Load())
	}
}

func TestWaitingEvalHonorsCancel(t *testing.T) {
	_, c, _ := newFakeCDP(t, nil)
	<-c.gate
	defer func() { c.gate <- struct{}{} }()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- c.Eval(ctx, echoFn, nil, nil) }()
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiting Eval ignored cancelled context")
	}
}

func TestReuseGlobalHandle(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Eval(context.Background(), echoFn, 2, nil); err != nil {
		t.Fatal(err)
	}
	if f.globalEvals.Load() != 1 {
		t.Fatalf("globalThis evaluations = %d, want 1", f.globalEvals.Load())
	}
}

func TestCloseIsFastAndBlocksEval(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	f.closeSlow = true
	if err := c.Eval(context.Background(), echoFn, 1, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("Close blocked on handshake")
	}
	err := c.Eval(context.Background(), echoFn, 2, nil)
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("got %v, want closed client", err)
	}
}

func TestLargeReply(t *testing.T) {
	_, c, _ := newFakeCDP(t, nil)
	big := strings.Repeat("a", 100_000)
	var out string
	if err := c.Eval(context.Background(), echoFn, big, &out); err != nil {
		t.Fatal(err)
	}
	if out != big {
		t.Fatalf("large reply truncated: %d bytes", len(out))
	}
}

func TestPressKeySendsDownAndUpOnce(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	if err := c.PressKey(context.Background(), contract.Key{Name: "ArrowUp", Code: 38}); err != nil {
		t.Fatal(err)
	}
	if err := c.PressKey(context.Background(), contract.Key{Name: "Enter", Code: 13, Text: "\r"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []string{"rawKeyDown ArrowUp 38 <nil>", "keyUp ArrowUp 38 <nil>", "keyDown Enter 13 \r", "keyUp Enter 13 <nil>"}
	if !slices.Equal(f.keyEvents, want) {
		t.Fatalf("events %q", f.keyEvents)
	}
}

func TestPressKeyAfterClose(t *testing.T) {
	_, c, _ := newFakeCDP(t, nil)
	_ = c.Close()
	if err := c.PressKey(context.Background(), contract.Key{Name: "Enter"}); err == nil {
		t.Fatal("closed client accepted a key")
	}
}

func TestPressKeyFailures(t *testing.T) {
	f, c, _ := newFakeCDP(t, nil)
	f.rejectKeys = true
	if err := c.PressKey(context.Background(), contract.Key{Name: "Enter"}); err == nil || c.conn != nil {
		t.Fatalf("got %v, connection kept: %v", err, c.conn != nil)
	}
	if len(f.keyEvents) != 1 {
		t.Fatalf("a failed key was repeated: %q", f.keyEvents)
	}

	noPage := []map[string]any{{"type": "page", "url": "about:blank"}}
	_, c, _ = newFakeCDP(t, noPage)
	if err := c.PressKey(context.Background(), contract.Key{Name: "Enter"}); !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
}
