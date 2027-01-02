package notification

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memQueue struct {
	mu    sync.Mutex
	items []domain.Notification
}

func (q *memQueue) Offer(_ context.Context, item domain.Notification) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, item)
	return nil
}

func (q *memQueue) Get(_ context.Context) (domain.Notification, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return domain.Notification{}, sql.ErrNoRows
	}
	item := q.items[0]
	q.items = q.items[1:]
	return item, nil
}

func (q *memQueue) IsEmpty(_ context.Context) (bool, error) {
	cnt, err := q.GetMessageCount(context.Background())
	return cnt == 0, err
}

func (q *memQueue) GetMessageCount(_ context.Context) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return int64(len(q.items)), nil
}

func (q *memQueue) Close() error { return nil }

type countingProvider struct {
	sent  atomic.Int64
	fail  bool
	delay time.Duration
}

func (p *countingProvider) Send(_ context.Context, _, _ string) error {
	time.Sleep(p.delay)
	p.sent.Add(1)
	if p.fail {
		return errors.New("unavailable")
	}
	return nil
}

func request(i int) domain.NotificationRequest {
	return domain.NotificationRequest{ServiceId: "svc", Subject: "subject", Message: string(rune('a' + i%26))}
}

func newTestDispatcher(t *testing.T, p NotificationProvider, q *memQueue) *NotificationDispatcher {
	t.Helper()
	d, err := NewDispatcher(map[string]NotificationProvider{"svc": p}, q)
	require.NoError(t, err)
	return d
}

func TestDispatcher_ShutdownDeliversBuffered(t *testing.T) {
	provider := &countingProvider{delay: 5 * time.Millisecond}
	d := newTestDispatcher(t, provider, &memQueue{})
	d.Start(2)

	for i := range 25 {
		require.NoError(t, d.Accept(request(i), "test"))
	}
	require.NoError(t, d.Shutdown(context.Background()))
	assert.EqualValues(t, 25, provider.sent.Load())
}

func TestDispatcher_AcceptAfterShutdown(t *testing.T) {
	d := newTestDispatcher(t, &countingProvider{}, &memQueue{})
	d.Start(1)
	require.NoError(t, d.Shutdown(context.Background()))

	assert.ErrorIs(t, d.Accept(request(0), "test"), ErrShuttingDown)
	// a second shutdown must not close the buffer twice
	require.NoError(t, d.Shutdown(context.Background()))
}

func TestDispatcher_ShutdownPersistsFailures(t *testing.T) {
	provider := &countingProvider{fail: true}
	q := &memQueue{}
	d := newTestDispatcher(t, provider, q)

	d.Start(3)
	for i := range 10 {
		require.NoError(t, d.Accept(request(i), "test"))
	}

	start := time.Now()
	require.NoError(t, d.Shutdown(context.Background()))
	assert.Less(t, time.Since(start), time.Second, "retries must not wait with backoff while shutting down")

	cnt, _ := q.GetMessageCount(context.Background())
	assert.EqualValues(t, 10, cnt, "every failed message is queued")
	assert.GreaterOrEqual(t, provider.sent.Load(), int64(10), "every message gets at least one attempt")
}

// Accept racing with Shutdown must neither panic (send on closed channel) nor lose a
// notification it accepted.
func TestDispatcher_ConcurrentAcceptAndShutdown(t *testing.T) {
	for range 20 {
		provider := &countingProvider{}
		d := newTestDispatcher(t, provider, &memQueue{})
		d.Start(4)

		var accepted atomic.Int64
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; ; j++ {
					err := d.Accept(request(i+j), "test")
					if errors.Is(err, ErrShuttingDown) {
						return
					}
					if assert.NoError(t, err) {
						accepted.Add(1)
					}
				}
			}()
		}

		time.Sleep(2 * time.Millisecond)
		require.NoError(t, d.Shutdown(context.Background()))
		wg.Wait()
		assert.Equal(t, accepted.Load(), provider.sent.Load())
	}
}

func TestDispatcher_QueuedMessageForRemovedService(t *testing.T) {
	q := &memQueue{}
	require.NoError(t, q.Offer(context.Background(), domain.Notification{ServiceId: "removed", Subject: "s", Message: "m"}))
	provider := &countingProvider{}
	d := newTestDispatcher(t, provider, q)
	d.Start(1)

	assert.NotPanics(t, func() { d.dequeueDue(context.Background()) })
	require.NoError(t, d.Shutdown(context.Background()))
	assert.EqualValues(t, 0, provider.sent.Load())
}

func TestDispatcher_AcceptSeveralServices(t *testing.T) {
	a, b := &countingProvider{}, &countingProvider{}
	d, err := NewDispatcher(map[string]NotificationProvider{"a": a, "b": b}, &memQueue{})
	require.NoError(t, err)
	d.Start(1)

	require.NoError(t, d.Accept(domain.NotificationRequest{ServiceId: "a, b", Subject: "s", Message: "m"}, "test"))
	// all or nothing: one unknown service rejects the request
	assert.ErrorIs(t, d.Accept(domain.NotificationRequest{ServiceId: "a,unknown", Subject: "s", Message: "m"}, "test"), ErrServiceNotFound)
	assert.ErrorIs(t, d.Accept(domain.NotificationRequest{ServiceId: " , ", Subject: "s", Message: "m"}, "test"), ErrServiceNotFound)

	require.NoError(t, d.Shutdown(context.Background()))
	assert.EqualValues(t, 1, a.sent.Load())
	assert.EqualValues(t, 1, b.sent.Load())
}
