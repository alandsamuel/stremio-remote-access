package pairing

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"stremio-remote/internal/config"
	"stremio-remote/internal/contract"
)

const testBaseURL = "http://192.168.1.20:8090"

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestService(t *testing.T) (*Service, *config.Store, string, *fakeClock) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(store, testBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Date(2026, 12, 29, 1, 30, 0, 0, time.UTC)}
	svc.now = clock.now
	return svc, store, path, clock
}

func secretFromLink(t *testing.T, link string) string {
	t.Helper()
	_, secret, ok := strings.Cut(link, "#pair=")
	if !ok || secret == "" {
		t.Fatalf("link %q", link)
	}
	return secret
}

func TestQRAndPINSuccess(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	if offer.PIN == "" || len(offer.PIN) != 6 {
		t.Fatalf("pin %q", offer.PIN)
	}
	if !strings.HasPrefix(offer.Link, testBaseURL+"/#pair=") {
		t.Fatalf("link %q", offer.Link)
	}
	if !bytes.HasPrefix(offer.QRPNG, []byte("\x89PNG")) {
		t.Fatal("qr is not a png")
	}

	token, err := svc.Pair(offer.PIN, "Living room", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := svc.Verify(token, "192.168.1.5")
	if !ok || dev.Name != "Living room" {
		t.Fatalf("verify %+v %v", dev, ok)
	}

	svc2, _, _, _ := newTestService(t)
	offer2, err := svc2.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token2, err := svc2.Pair(secretFromLink(t, offer2.Link), "Kitchen", "10.0.0.3")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc2.Verify(token2, "192.168.1.5"); !ok {
		t.Fatal("qr pair token rejected")
	}
}

func TestExpiry(t *testing.T) {
	svc, _, _, clock := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	clock.add(offerTTL)
	if _, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2"); !errors.Is(err, contract.ErrUnauthorized) {
		t.Fatalf("expired pin: %v", err)
	}
	renewed, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	if renewed.PIN == offer.PIN && renewed.Link == offer.Link {
		t.Fatal("expired offer was not renewed")
	}
	if _, err := svc.Pair(renewed.PIN, "Phone", "10.0.0.2"); err != nil {
		t.Fatal(err)
	}
}

func TestReuse(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pair(offer.PIN, "Phone", "10.0.0.3"); !errors.Is(err, contract.ErrUnauthorized) {
		t.Fatalf("reused pin: %v", err)
	}

	offer, err = svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	secret := secretFromLink(t, offer.Link)
	if _, err := svc.Pair(secret, "Phone", "10.0.0.4"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pair(secret, "Phone", "10.0.0.5"); !errors.Is(err, contract.ErrUnauthorized) {
		t.Fatalf("reused secret: %v", err)
	}
}

func wrongCode(pin string) string {
	if pin == "000000" {
		return "000001"
	}
	return "000000"
}

func TestLockoutAndRecovery(t *testing.T) {
	svc, _, _, clock := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	ip := "10.0.0.9"
	bad := wrongCode(offer.PIN)
	for i := 0; i < lockoutFailures; i++ {
		if _, err := svc.Pair(bad, "Phone", ip); !errors.Is(err, contract.ErrUnauthorized) {
			t.Fatalf("fail %d: %v", i, err)
		}
	}
	if _, err := svc.Pair(offer.PIN, "Phone", ip); !errors.Is(err, contract.ErrRateLimited) {
		t.Fatalf("blocked: %v", err)
	}
	if _, err := svc.Pair(offer.PIN, "Phone", "10.0.0.8"); err != nil {
		t.Fatalf("other ip should still pair: %v", err)
	}

	clock.add(lockoutWindow + time.Second)
	renewed, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pair(renewed.PIN, "Phone", ip); err != nil {
		t.Fatalf("recovered: %v", err)
	}
}

func TestRestartKeepsDevices(t *testing.T) {
	svc, _, path, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.Pair(offer.PIN, "Bedroom", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := New(store, testBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := again.Verify(token, "192.168.1.5")
	if !ok || dev.Name != "Bedroom" {
		t.Fatalf("restart verify %+v %v", dev, ok)
	}
	if len(again.Devices()) != 1 {
		t.Fatalf("devices %+v", again.Devices())
	}
}

func TestRevokeTakesEffectAtOnce(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := svc.Verify(token, "192.168.1.5")
	if !ok {
		t.Fatal("token rejected before revoke")
	}
	if err := svc.Revoke(dev.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.Verify(token, "192.168.1.5"); ok {
		t.Fatal("revoked token still worked")
	}
	if err := svc.Revoke(dev.ID); !errors.Is(err, contract.ErrNotFound) {
		t.Fatalf("second revoke: %v", err)
	}
}

func TestNoRawTokenOnDisk(t *testing.T) {
	svc, _, path, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("raw token found on disk")
	}
	if !bytes.Contains(raw, []byte("tokenHash")) {
		t.Fatal("token hash missing from disk")
	}
}

func TestConcurrentPairing(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Pair(offer.PIN, "Phone", fmt.Sprintf("10.0.0.%d", i+2))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	var ok, fail int
	for err := range results {
		if err == nil {
			ok++
			continue
		}
		if !errors.Is(err, contract.ErrUnauthorized) {
			t.Fatalf("unexpected pair error: %v", err)
		}
		fail++
	}
	if ok != 1 || fail != 1 {
		t.Fatalf("successes %d failures %d", ok, fail)
	}
	if len(svc.Devices()) != 1 {
		t.Fatalf("devices %+v", svc.Devices())
	}
}

func TestPINKeepsLeadingZeros(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	var buf bytes.Buffer
	var pinBytes [4]byte
	binary.BigEndian.PutUint32(pinBytes[:], 42)
	buf.Write(pinBytes[:])
	buf.Write(bytes.Repeat([]byte{1}, secretBytes+tokenBytes+idBytes+64))
	svc.rand = &buf
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	if offer.PIN != "000042" {
		t.Fatalf("pin %q", offer.PIN)
	}
}

func TestDeviceNameSanitized(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 50)
	token, err := svc.Pair(offer.PIN, "  hi\x00\nthere  ", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	dev, _ := svc.Verify(token, "192.168.1.5")
	if dev.Name != "hithere" {
		t.Fatalf("name %q", dev.Name)
	}

	offer, err = svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err = svc.Pair(offer.PIN, "   ", "10.0.0.3")
	if err != nil {
		t.Fatal(err)
	}
	dev, _ = svc.Verify(token, "192.168.1.5")
	if dev.Name != "Phone" {
		t.Fatalf("empty name %q", dev.Name)
	}

	offer, err = svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err = svc.Pair(offer.PIN, long, "10.0.0.4")
	if err != nil {
		t.Fatal(err)
	}
	dev, _ = svc.Verify(token, "192.168.1.5")
	if dev.Name != strings.Repeat("a", 40) {
		t.Fatalf("trimmed name %q", dev.Name)
	}
}

func TestVerifyDoesNotWriteAndCloseSavesLastSeen(t *testing.T) {
	svc, _, path, clock := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	clock.add(2 * time.Minute)
	dev, ok := svc.Verify(token, "192.168.1.5")
	if !ok {
		t.Fatal("verify failed")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("verify wrote the config file")
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	recs := store.Devices()
	if len(recs) != 1 || !recs[0].LastSeen.Equal(dev.LastSeen) {
		t.Fatalf("last seen not saved: %+v want %v", recs, dev.LastSeen)
	}
}

func TestAttemptTrackerBounded(t *testing.T) {
	tr := newTracker(3)
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	tr.fail("a", now)
	tr.fail("b", now.Add(time.Second))
	tr.fail("c", now.Add(2*time.Second))
	tr.fail("d", now.Add(3*time.Second))
	if len(tr.byIP) != 3 {
		t.Fatalf("size %d", len(tr.byIP))
	}
	if _, ok := tr.byIP["a"]; ok {
		t.Fatal("oldest ip was not evicted")
	}
}

func TestVoidPINAfterTwentyFailures(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	bad := wrongCode(offer.PIN)
	for i := 0; i < voidAfterFailures; i++ {
		ip := fmt.Sprintf("10.0.%d.%d", 1+i/10, i%10)
		if _, err := svc.Pair(bad, "Phone", ip); !errors.Is(err, contract.ErrUnauthorized) {
			t.Fatalf("fail %d: %v", i, err)
		}
	}
	if _, err := svc.Pair(offer.PIN, "Phone", "10.0.0.2"); !errors.Is(err, contract.ErrUnauthorized) {
		t.Fatalf("voided pin still worked: %v", err)
	}
}
