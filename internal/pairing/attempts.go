package pairing

import "time"

// tracker counts recent pairing failures per IP. Size is capped so a flood of
// addresses cannot grow without bound.
type tracker struct {
	max  int
	byIP map[string][]time.Time
}

func newTracker(max int) *tracker {
	return &tracker{max: max, byIP: make(map[string][]time.Time)}
}

func (t *tracker) blocked(ip string, now time.Time) bool {
	fails := t.recent(ip, now)
	return len(fails) >= lockoutFailures
}

func (t *tracker) fail(ip string, now time.Time) {
	t.prune(now)
	t.byIP[ip] = append(t.recent(ip, now), now)
	t.evict()
}

func (t *tracker) reset(ip string) {
	delete(t.byIP, ip)
}

func (t *tracker) recent(ip string, now time.Time) []time.Time {
	fails := t.byIP[ip]
	cut := now.Add(-lockoutWindow)
	i := 0
	for i < len(fails) && !fails[i].After(cut) {
		i++
	}
	if i == 0 {
		return fails
	}
	kept := append([]time.Time(nil), fails[i:]...)
	if len(kept) == 0 {
		delete(t.byIP, ip)
		return nil
	}
	t.byIP[ip] = kept
	return kept
}

func (t *tracker) prune(now time.Time) {
	for ip := range t.byIP {
		t.recent(ip, now)
	}
}

func (t *tracker) evict() {
	// ponytail: linear scan to drop the stalest IP; swap for an LRU list if the cap is raised a lot.
	for len(t.byIP) > t.max {
		var oldestIP string
		var oldest time.Time
		first := true
		for ip, fails := range t.byIP {
			last := fails[len(fails)-1]
			if first || last.Before(oldest) {
				oldestIP = ip
				oldest = last
				first = false
			}
		}
		delete(t.byIP, oldestIP)
	}
}
