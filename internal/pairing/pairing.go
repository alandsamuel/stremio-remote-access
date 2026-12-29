// Package pairing issues one-time offers, device tokens, and last-seen updates.
package pairing

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"rsc.io/qr"
	"stremio-remote/internal/config"
	"stremio-remote/internal/contract"
)

const (
	offerTTL          = 5 * time.Minute
	lockoutWindow     = 10 * time.Minute
	lockoutFailures   = 10
	voidAfterFailures = 20
	lastSeenSaveEvery = time.Hour
	macCheckAfter     = time.Minute
	tokenBytes        = 32
	secretBytes       = 16
	idBytes           = 8
	pinMod            = 1_000_000
	pinLimit          = (1 << 32) / pinMod * pinMod
	maxDeviceName     = 40
	defaultDeviceName = "Phone"
	maxTrackedIPs     = 1024
)

// Service implements contract.Pairing.
type Service struct {
	store   *config.Store
	baseURL string
	now     func() time.Time
	rand    io.Reader
	mac     func(ip string) string

	mu        sync.Mutex
	offer     offer
	devices   []device
	fails     int
	attempts  *tracker
	dirty     bool
	lastSaved time.Time
}

type offer struct {
	pin       string
	secret    string
	link      string
	qrPNG     []byte
	expiresAt time.Time
	live      bool
}

type device struct {
	id       string
	name     string
	hash     [sha256.Size]byte
	pairedAt time.Time
	lastSeen time.Time
	ip       string
	mac      string
}

// New loads devices from store. Offers are created on the first Offer call.
func New(store *config.Store, baseURL string) (*Service, error) {
	if store == nil {
		return nil, errors.New("pairing store is nil")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, errors.New("pairing base URL is empty")
	}
	s := &Service{
		store:    store,
		baseURL:  baseURL,
		now:      time.Now,
		rand:     rand.Reader,
		mac:      neighborMAC,
		attempts: newTracker(maxTrackedIPs),
	}
	if err := s.loadDevices(); err != nil {
		return nil, err
	}
	s.lastSaved = s.now()
	return s, nil
}

// Close writes any last-seen times that are still only in memory.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLastSeenLocked(true)
}

// Pair accepts the current PIN or link secret and returns a new device token.
func (s *Service) Pair(code, deviceName, remoteIP string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if s.attempts.blocked(remoteIP, now) {
		return "", contract.ErrRateLimited
	}
	if !s.offer.live || !now.Before(s.offer.expiresAt) {
		s.recordFailureLocked(remoteIP, now)
		return "", contract.ErrUnauthorized
	}
	if !codeMatches(code, s.offer.pin, s.offer.secret) {
		s.recordFailureLocked(remoteIP, now)
		if s.fails >= voidAfterFailures {
			s.offer.live = false
		}
		return "", contract.ErrUnauthorized
	}

	token, hash, err := s.newTokenLocked()
	if err != nil {
		return "", err
	}
	id, err := randomHex(s.rand, idBytes)
	if err != nil {
		return "", err
	}
	dev := device{
		id:       id,
		name:     sanitizeName(deviceName),
		hash:     hash,
		pairedAt: now,
		lastSeen: now,
		ip:       remoteIP,
		mac:      s.mac(remoteIP),
	}
	s.devices = append(s.devices, dev)
	s.offer.live = false
	s.fails = 0
	s.attempts.reset(remoteIP)
	if err := s.persistLocked(); err != nil {
		s.devices = s.devices[:len(s.devices)-1]
		s.offer.live = true
		return "", err
	}
	s.dirty = false
	s.lastSaved = now
	return token, nil
}

// Verify checks a device token. It updates last seen and the address in memory and never writes disk.
func (s *Service) Verify(token, remoteIP string) (contract.Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := sha256.Sum256([]byte(token))
	idx := -1
	for i := range s.devices {
		if subtle.ConstantTimeCompare(s.devices[i].hash[:], sum[:]) == 1 {
			idx = i
		}
	}
	if idx < 0 {
		return contract.Device{}, false
	}
	dev, now := &s.devices[idx], s.now()
	// A phone asks every second, so only look when it moved or was away.
	if dev.ip != remoteIP || now.Sub(dev.lastSeen) > macCheckAfter {
		dev.ip, dev.mac = remoteIP, s.mac(remoteIP)
	}
	dev.lastSeen = now
	s.dirty = true
	return dev.contract(), true
}

// Offer returns the current invitation, creating one when none is live.
func (s *Service) Offer() (contract.Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.flushLastSeenLocked(false); err != nil {
		return contract.Offer{}, err
	}
	if !s.offer.live || !s.now().Before(s.offer.expiresAt) {
		if err := s.renewLocked(); err != nil {
			return contract.Offer{}, err
		}
	}
	return s.offer.contract(), nil
}

// NewOffer discards the current invitation and creates a new one.
func (s *Service) NewOffer() (contract.Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.renewLocked(); err != nil {
		return contract.Offer{}, err
	}
	return s.offer.contract(), nil
}

// Devices lists paired phones. Last-seen times are saved at most once per hour.
func (s *Service) Devices() []contract.Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.flushLastSeenLocked(false)
	out := make([]contract.Device, len(s.devices))
	for i := range s.devices {
		out[i] = s.devices[i].contract()
	}
	return out
}

// Revoke removes a device so its token stops working immediately.
func (s *Service) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.devices {
		if s.devices[i].id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return contract.ErrNotFound
	}
	prev := append([]device(nil), s.devices...)
	s.devices = append(s.devices[:idx], s.devices[idx+1:]...)
	if err := s.persistLocked(); err != nil {
		s.devices = prev
		return err
	}
	s.dirty = false
	s.lastSaved = s.now()
	return nil
}

func (s *Service) loadDevices() error {
	records := s.store.Devices()
	s.devices = make([]device, 0, len(records))
	for _, rec := range records {
		hash, err := hex.DecodeString(rec.TokenHash)
		if err != nil || len(hash) != sha256.Size {
			return fmt.Errorf("device %s: bad token hash", rec.ID)
		}
		var sum [sha256.Size]byte
		copy(sum[:], hash)
		s.devices = append(s.devices, device{
			id:       rec.ID,
			name:     rec.Name,
			hash:     sum,
			pairedAt: rec.PairedAt,
			lastSeen: rec.LastSeen,
			ip:       rec.IP,
			mac:      rec.MAC,
		})
	}
	return nil
}

func (s *Service) persistLocked() error {
	records := make([]config.Record, len(s.devices))
	for i, d := range s.devices {
		records[i] = config.Record{
			ID:        d.id,
			Name:      d.name,
			TokenHash: hex.EncodeToString(d.hash[:]),
			PairedAt:  d.pairedAt,
			LastSeen:  d.lastSeen,
			IP:        d.ip,
			MAC:       d.mac,
		}
	}
	return s.store.ReplaceDevices(records)
}

func (s *Service) flushLastSeenLocked(force bool) error {
	if !s.dirty {
		return nil
	}
	if !force && s.now().Sub(s.lastSaved) < lastSeenSaveEvery {
		return nil
	}
	if err := s.persistLocked(); err != nil {
		return err
	}
	s.dirty = false
	s.lastSaved = s.now()
	return nil
}

func (s *Service) renewLocked() error {
	pin, err := randomPIN(s.rand)
	if err != nil {
		return err
	}
	secret, err := randomHex(s.rand, secretBytes)
	if err != nil {
		return err
	}
	link := s.baseURL + "/#pair=" + secret
	code, err := qr.Encode(link, qr.M)
	if err != nil {
		return fmt.Errorf("qr: %w", err)
	}
	s.offer = offer{
		pin:       pin,
		secret:    secret,
		link:      link,
		qrPNG:     code.PNG(),
		expiresAt: s.now().Add(offerTTL),
		live:      true,
	}
	s.fails = 0
	return nil
}

func (s *Service) recordFailureLocked(ip string, now time.Time) {
	s.fails++
	s.attempts.fail(ip, now)
}

func (s *Service) newTokenLocked() (string, [sha256.Size]byte, error) {
	token, err := randomHex(s.rand, tokenBytes)
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	return token, sha256.Sum256([]byte(token)), nil
}

func (o offer) contract() contract.Offer {
	return contract.Offer{
		PIN:       o.pin,
		Link:      o.link,
		QRPNG:     append([]byte(nil), o.qrPNG...),
		ExpiresAt: o.expiresAt,
	}
}

func (d device) contract() contract.Device {
	return contract.Device{
		ID:       d.id,
		Name:     d.name,
		PairedAt: d.pairedAt,
		LastSeen: d.lastSeen,
		IP:       d.ip,
		MAC:      d.mac,
	}
}

func codeMatches(code, pin, secret string) bool {
	pinOK := subtle.ConstantTimeCompare([]byte(code), []byte(pin)) == 1
	secretOK := subtle.ConstantTimeCompare([]byte(code), []byte(secret)) == 1
	return pinOK || secretOK
}

func randomPIN(r io.Reader) (string, error) {
	var buf [4]byte
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return "", err
		}
		n := binary.BigEndian.Uint32(buf[:])
		if n < pinLimit {
			return fmt.Sprintf("%06d", n%pinMod), nil
		}
	}
}

func randomHex(r io.Reader, n int) (string, error) {
	raw := make([]byte, n)
	if _, err := io.ReadFull(r, raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.TrimSpace(b.String())
	if name == "" {
		return defaultDeviceName
	}
	if utf8.RuneCountInString(name) <= maxDeviceName {
		return name
	}
	runes := []rune(name)
	return string(runes[:maxDeviceName])
}

var _ contract.Pairing = (*Service)(nil)
