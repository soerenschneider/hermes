package notification

import (
	"crypto/sha256"
	"sync"
	"time"

	"github.com/soerenschneider/hermes/internal/domain"
)

// deduplicator drops notifications identical to one accepted within the window. The
// window starts at the first occurrence and is not extended by duplicates, so a message
// repeated every minute is still delivered once per window instead of being muted.
type deduplicator struct {
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	seen      map[[sha256.Size]byte]time.Time
	lastPrune time.Time
}

func newDeduplicator(window time.Duration) *deduplicator {
	return &deduplicator{
		window: window,
		now:    time.Now,
		seen:   make(map[[sha256.Size]byte]time.Time),
	}
}

// isDuplicate reports whether an identical notification for the same service was seen
// within the window, and records it otherwise.
func (d *deduplicator) isDuplicate(n domain.Notification) bool {
	key := dedupKey(n)
	now := d.now()

	d.mu.Lock()
	defer d.mu.Unlock()

	d.prune(now)
	if first, ok := d.seen[key]; ok && now.Sub(first) < d.window {
		return true
	}
	d.seen[key] = now
	return false
}

// prune forgets expired entries, at most once per window.
func (d *deduplicator) prune(now time.Time) {
	if now.Sub(d.lastPrune) < d.window {
		return
	}
	for key, first := range d.seen {
		if now.Sub(first) >= d.window {
			delete(d.seen, key)
		}
	}
	d.lastPrune = now
}

func dedupKey(n domain.Notification) [sha256.Size]byte {
	h := sha256.New()
	// NUL separated, so "a"+"bc" and "ab"+"c" differ
	for _, part := range []string{n.ServiceId, n.Subject, n.Message} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}
