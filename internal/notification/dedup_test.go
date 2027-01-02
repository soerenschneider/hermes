package notification

import (
	"context"
	"testing"
	"time"

	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestDedup() (*deduplicator, *fakeClock) {
	clock := &fakeClock{t: time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)}
	d := newDeduplicator(5 * time.Minute)
	d.now = clock.now
	return d, clock
}

func n(service, subject, message string) domain.Notification {
	return domain.Notification{ServiceId: service, Subject: subject, Message: message}
}

func TestDeduplicator_Window(t *testing.T) {
	d, clock := newTestDedup()

	assert.False(t, d.isDuplicate(n("svc", "backup", "failed")))
	clock.advance(4 * time.Minute)
	assert.True(t, d.isDuplicate(n("svc", "backup", "failed")))

	// the window runs from the first occurrence: duplicates do not extend it
	clock.advance(time.Minute)
	assert.False(t, d.isDuplicate(n("svc", "backup", "failed")), "delivered again after 5 minutes")
	assert.True(t, d.isDuplicate(n("svc", "backup", "failed")))
}

func TestDeduplicator_Key(t *testing.T) {
	d, _ := newTestDedup()

	assert.False(t, d.isDuplicate(n("svc", "backup", "failed")))
	assert.False(t, d.isDuplicate(n("other", "backup", "failed")), "per service")
	assert.False(t, d.isDuplicate(n("svc", "backup", "failed again")), "different message")
	assert.False(t, d.isDuplicate(n("svc", "backup!", "failed")), "different subject")
	assert.False(t, d.isDuplicate(n("svc", "backupf", "ailed")), "field boundaries matter")
}

func TestDeduplicator_Prune(t *testing.T) {
	d, clock := newTestDedup()
	for _, msg := range []string{"a", "b", "c"} {
		d.isDuplicate(n("svc", "s", msg))
	}
	clock.advance(6 * time.Minute)
	d.isDuplicate(n("svc", "s", "d"))
	assert.Len(t, d.seen, 1, "expired entries are forgotten")
}

func TestDispatcher_Deduplication(t *testing.T) {
	provider := &countingProvider{}
	q := &memQueue{}
	d, err := NewDispatcher(map[string]NotificationProvider{"svc": provider, "other": provider}, q, WithDeduplication(5*time.Minute))
	require.NoError(t, err)
	d.Start(1)

	req := domain.NotificationRequest{ServiceId: "svc", Subject: "disk", Message: "full"}
	require.NoError(t, d.Accept(req, "test"))
	require.NoError(t, d.Accept(req, "test"), "a duplicate is accepted, just not delivered")
	req.ServiceId = "svc,other"
	require.NoError(t, d.Accept(req, "test"))

	// queued retries are never deduplicated
	require.NoError(t, q.Offer(context.Background(), domain.Notification{ServiceId: "svc", Subject: "disk", Message: "full"}))
	d.dequeueDue(context.Background())

	require.NoError(t, d.Shutdown(context.Background()))
	assert.EqualValues(t, 3, provider.sent.Load(), "svc once, other once, the queued retry once")
}

func TestWithDeduplication(t *testing.T) {
	d, err := NewDispatcher(map[string]NotificationProvider{"svc": &countingProvider{}}, &memQueue{}, WithDeduplication(0))
	require.NoError(t, err)
	assert.Nil(t, d.dedup, "0 disables deduplication")

	_, err = NewDispatcher(map[string]NotificationProvider{"svc": &countingProvider{}}, &memQueue{}, WithDeduplication(-time.Second))
	assert.Error(t, err)
}
