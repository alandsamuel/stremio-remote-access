package pairing

import (
	"encoding/binary"
	"path/filepath"
	"testing"
	"time"

	"stremio-remote/internal/config"
)

func TestFindMAC(t *testing.T) {
	row := func(length uint32, last byte, ip [4]byte, kind uint32) []byte {
		b := make([]byte, arpRow)
		binary.LittleEndian.PutUint32(b[4:], length)
		copy(b[8:], []byte{0xaa, 0xbb, 0xcc, 0, 1, last})
		copy(b[16:], ip[:])
		binary.LittleEndian.PutUint32(b[20:], kind)
		return b
	}
	phone, gone, tunnel := [4]byte{192, 168, 1, 5}, [4]byte{192, 168, 1, 6}, [4]byte{100, 64, 0, 2}
	table := binary.LittleEndian.AppendUint32(nil, 3)
	table = append(table, row(macLen, 9, gone, arpInvalid)...)
	table = append(table, row(0, 9, tunnel, 3)...)
	table = append(table, row(macLen, 5, phone, 3)...)

	if got := findMAC(table, phone); got != "aa:bb:cc:00:01:05" {
		t.Errorf("phone = %q", got)
	}
	for _, ip := range [][4]byte{gone, tunnel, {10, 0, 0, 1}} {
		if got := findMAC(table, ip); got != "" {
			t.Errorf("%v = %q, want none", ip, got)
		}
	}
	if got := findMAC(table[:len(table)-1], phone); got != "" {
		t.Errorf("cut off table = %q", got)
	}
}

func TestNeighborMACUnknown(t *testing.T) {
	for _, ip := range []string{"", "not an ip", "::1", "192.0.2.77"} {
		if got := neighborMAC(ip); got != "" {
			t.Errorf("%q = %q", ip, got)
		}
	}
}

func TestDeviceNetworkDetails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(store, "http://192.168.1.2:8090")
	if err != nil {
		t.Fatal(err)
	}
	now, lookups := time.Now(), 0
	svc.now = func() time.Time { return now }
	svc.mac = func(ip string) string {
		lookups++
		if ip == "100.64.0.2" {
			return ""
		}
		return "mac of " + ip
	}
	offer, err := svc.Offer()
	if err != nil {
		t.Fatal(err)
	}
	token, err := svc.Pair(offer.PIN, "Phone", "192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	check := func(ip, mac string, wantLookups int) {
		t.Helper()
		d := svc.Devices()[0]
		if d.IP != ip || d.MAC != mac || lookups != wantLookups {
			t.Fatalf("got %q %q after %d lookups", d.IP, d.MAC, lookups)
		}
	}
	check("192.168.1.5", "mac of 192.168.1.5", 1)
	svc.Verify(token, "192.168.1.5") // a poll does not look it up again
	check("192.168.1.5", "mac of 192.168.1.5", 1)
	now = now.Add(2 * macCheckAfter)
	svc.Verify(token, "192.168.1.5") // back after a while
	check("192.168.1.5", "mac of 192.168.1.5", 2)
	svc.Verify("wrong", "10.0.0.9")
	check("192.168.1.5", "mac of 192.168.1.5", 2)
	svc.Verify(token, "100.64.0.2")
	check("100.64.0.2", "", 3)

	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = config.Load(path); err != nil {
		t.Fatal(err)
	}
	if svc, err = New(store, "http://192.168.1.2:8090"); err != nil {
		t.Fatal(err)
	}
	if d := svc.Devices()[0]; d.IP != "100.64.0.2" {
		t.Fatalf("after a restart: %q", d.IP)
	}
}
