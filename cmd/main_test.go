package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/notification"
	"github.com/soerenschneider/hermes/internal/queue/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nopProvider struct{}

func (nopProvider) Send(context.Context, string, string) error { return nil }

// blockingSource runs until ctx is cancelled, like a healthy event source.
type blockingSource struct{ stopped chan struct{} }

func (s *blockingSource) Listen(ctx context.Context, _ events.Dispatcher) error {
	<-ctx.Done()
	close(s.stopped)
	return nil
}

type funcSource func(ctx context.Context) error

func (f funcSource) Listen(ctx context.Context, _ events.Dispatcher) error { return f(ctx) }

func testDeps(t *testing.T, sources ...events.EventSource) *Deps {
	t.Helper()
	q, err := sqlite.New(":memory:")
	require.NoError(t, err)
	d, err := notification.NewDispatcher(map[string]notification.NotificationProvider{"svc": nopProvider{}}, q)
	require.NoError(t, err)
	return &Deps{queue: q, cortex: d, eventSources: sources}
}

func runWithTimeout(t *testing.T, ctx context.Context, deps *Deps) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run(ctx, deps) }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return")
		return nil
	}
}

func TestRun_SourceFailsToStart(t *testing.T) {
	healthy := &blockingSource{stopped: make(chan struct{})}
	failing := funcSource(func(context.Context) error { return errors.New("bind: address already in use") })

	err := runWithTimeout(t, context.Background(), testDeps(t, healthy, failing))
	require.ErrorIs(t, err, errSourceFailed)
	assert.ErrorContains(t, err, "address already in use")
	assert.Eventually(t, func() bool {
		select {
		case <-healthy.stopped:
			return true
		default:
			return false
		}
	}, time.Second, 10*time.Millisecond, "the other sources are shut down")
}

func TestRun_SourceStopsUnexpectedly(t *testing.T) {
	healthy := &blockingSource{stopped: make(chan struct{})}
	quitter := funcSource(func(context.Context) error { return nil })

	err := runWithTimeout(t, context.Background(), testDeps(t, healthy, quitter))
	require.ErrorIs(t, err, errSourceFailed)
	assert.ErrorContains(t, err, "stopped unexpectedly")
}

func TestRun_Signal(t *testing.T) {
	healthy := &blockingSource{stopped: make(chan struct{})}
	// errors returned while shutting down are not failures
	noisy := funcSource(func(ctx context.Context) error {
		<-ctx.Done()
		return errors.New("connection closed")
	})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	require.NoError(t, runWithTimeout(t, ctx, testDeps(t, healthy, noisy)))
}
