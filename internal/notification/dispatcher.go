package notification

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/queue"
	"github.com/soerenschneider/hermes/internal/validation"
	"go.uber.org/multierr"
)

const (
	maxQueueRetries           = 20
	defaultQueueRetryInterval = 1 * time.Minute
	sendTimeout               = 2 * time.Second
	queueTimeout              = 5 * time.Second
)

// ErrShuttingDown is returned by Accept once Shutdown has been called.
var ErrShuttingDown = errors.New("dispatcher is shutting down")

type DispatcherOpts func(*NotificationDispatcher) error

type NotificationDispatcher struct {
	providers map[string]NotificationProvider

	retryQueue         queue.Queue
	retryQueueInterval time.Duration

	acceptBuffer    chan domain.Notification
	deadLetterQueue NotificationProvider
	dedup           *deduplicator

	// mu guards closing acceptBuffer: senders hold the read lock, Shutdown the write lock.
	mu     sync.RWMutex
	closed bool
	// draining is cancelled when Shutdown starts: retries stop waiting, failures are queued
	draining    context.Context
	stopRetries context.CancelFunc

	startOnce        sync.Once
	workers          sync.WaitGroup
	stopReconcile    context.CancelFunc
	reconcileStopped chan struct{}
}

func NewDispatcher(providers map[string]NotificationProvider, queueImpl queue.Queue, opts ...DispatcherOpts) (*NotificationDispatcher, error) {
	if len(providers) == 0 {
		return nil, errors.New("no notification services provided")
	}

	dispatcher := &NotificationDispatcher{
		providers:          providers,
		retryQueue:         queueImpl,
		retryQueueInterval: defaultQueueRetryInterval,
		acceptBuffer:       make(chan domain.Notification, 30),
	}
	dispatcher.draining, dispatcher.stopRetries = context.WithCancel(context.Background())

	var errs error
	for _, opt := range opts {
		if err := opt(dispatcher); err != nil {
			errs = multierr.Append(errs, err)
		}
	}

	return dispatcher, errs
}

func (d *NotificationDispatcher) Accept(notification domain.NotificationRequest, eventSource string) error {
	if err := validation.Validate(notification); err != nil {
		metrics.NotificationValidationErrors.WithLabelValues(eventSource).Inc()
		return err
	}

	// service_id may name several services, separated by commas: all must exist
	notifications := domain.FromNotification(notification)
	if len(notifications) == 0 {
		return fmt.Errorf("no service in %q: %w", notification.ServiceId, ErrServiceNotFound)
	}
	for _, n := range notifications {
		if !d.hasServiceDefined(n.ServiceId) {
			return fmt.Errorf("no dead letter queue defined and service %q is unknown: %w", n.ServiceId, ErrServiceNotFound)
		}
	}

	if d.dedup != nil {
		unique := notifications[:0]
		for _, n := range notifications {
			if d.dedup.isDuplicate(n) {
				metrics.NotificationsDeduplicated.WithLabelValues(n.ServiceId).Inc()
				log.Debug().Str("service", n.ServiceId).Str("source", eventSource).Msg("dropping duplicate notification")
				continue
			}
			unique = append(unique, n)
		}
		notifications = unique
	}

	// notifications from the retry queue are enqueued directly and never deduplicated
	return d.enqueue(notifications...)
}

// enqueue hands notifications to the workers. It blocks while the buffer is full and
// fails once Shutdown has been called.
func (d *NotificationDispatcher) enqueue(items ...domain.Notification) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.closed {
		return ErrShuttingDown
	}

	for _, item := range items {
		d.acceptBuffer <- item
	}
	return nil
}

// Start starts the given number of workers that deliver notifications, and the
// reconciliation of the retry queue. It must be called once; stop it with Shutdown.
func (d *NotificationDispatcher) Start(workers int) {
	d.startOnce.Do(func() {
		for range workers {
			d.workers.Add(1)
			go func() {
				defer d.workers.Done()
				for item := range d.acceptBuffer {
					d.send(item)
				}
			}()
		}

		ctx, cancel := context.WithCancel(context.Background())
		d.stopReconcile = cancel
		d.reconcileStopped = make(chan struct{})
		go func() {
			defer close(d.reconcileStopped)
			d.reconcileQueue(ctx)
		}()
	})
}

// Shutdown stops accepting notifications, delivers the buffered ones and waits for the
// workers to finish. Delivery is attempted once per notification: failures go to the
// retry queue, so nothing accepted is lost. Stop the event sources before calling it.
func (d *NotificationDispatcher) Shutdown(ctx context.Context) error {
	if d.stopReconcile != nil {
		d.stopReconcile()
		<-d.reconcileStopped
	}

	d.stopRetries()
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.acceptBuffer)
	}
	d.mu.Unlock()

	done := make(chan struct{})
	go func() {
		d.workers.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("not all notifications delivered: %w", ctx.Err())
	}
}

func (d *NotificationDispatcher) reconcileQueue(ctx context.Context) {
	ticker := time.NewTicker(d.retryQueueInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.dequeueDue(ctx)
		}
	}
}

// dequeueDue moves all notifications whose retry date has passed to the workers.
func (d *NotificationDispatcher) dequeueDue(ctx context.Context) {
	// the count includes notifications that are not due yet; it bounds the loop
	cnt, _ := d.retryQueue.GetMessageCount(ctx)
	for range cnt {
		msg, err := d.retryQueue.Get(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return
		}
		if err != nil {
			metrics.QueueErrors.WithLabelValues("dequeue").Inc()
			log.Debug().Err(err).Msg("could not dequeue message")
			return
		}

		if err := d.enqueue(msg); err != nil {
			// shutting down: put it back, it has been removed from the queue already
			d.offer(msg)
			return
		}
	}
}

func (d *NotificationDispatcher) getNotificationService(serviceId string) NotificationProvider {
	svc, ok := d.providers[serviceId]
	if ok {
		return svc
	}

	if d.deadLetterQueue == nil {
		return nil
	}

	return d.deadLetterQueue
}

// HasService reports whether notifications for serviceId can be delivered, either by a
// configured provider or by the dead letter queue.
func (d *NotificationDispatcher) HasService(serviceId string) bool {
	return d.hasServiceDefined(serviceId)
}

func (d *NotificationDispatcher) hasServiceDefined(serviceId string) bool {
	_, ok := d.providers[serviceId]
	if ok {
		return true
	}

	return d.deadLetterQueue != nil
}

func (d *NotificationDispatcher) send(item domain.Notification) {
	svc := d.getNotificationService(item.ServiceId)
	if svc == nil {
		// e.g. a queued notification for a service that has been removed from the config
		metrics.NotificationDispatchErrors.WithLabelValues(item.ServiceId).Inc()
		log.Warn().Int64("id", item.Id).Str("service", item.ServiceId).Msg("dropping message for unknown service")
		return
	}

	// the last delivery error: once retries are stopped, backoff returns its context's error
	var sendErr error
	dispatch := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
		defer cancel()
		metrics.NotificationDispatchRetries.WithLabelValues(item.ServiceId).Inc()
		start := time.Now()
		sendErr = svc.Send(ctx, item.Subject, item.Message)
		metrics.NotificationDispatchTime.WithLabelValues(item.ServiceId).Observe(time.Since(start).Seconds())
		return sendErr
	}

	// the first attempt is always made; once shutting down, failures are queued right away
	impl := backoff.WithContext(backoff.WithMaxRetries(backoff.NewExponentialBackOff(), 3), d.draining)
	if err := backoff.Retry(dispatch, impl); err != nil {
		item.UnsuccessfulAttempts += 1
		metrics.NotificationDispatchErrors.WithLabelValues(item.ServiceId).Inc()
		log.Warn().Err(sendErr).Str("service", item.ServiceId).Int("retries", item.UnsuccessfulAttempts).Msg("could not dispatch message, adding to retryQueue")

		if item.UnsuccessfulAttempts >= maxQueueRetries {
			log.Warn().Int64("id", item.Id).Msgf("Dropping message after %d failed retries", item.UnsuccessfulAttempts)
			return
		}

		item.RetryDate = time.Now().Add(queue.ExponentialBackoff(item.UnsuccessfulAttempts, 5*time.Second, 36*time.Hour))
		d.offer(item)
	}
}

func (d *NotificationDispatcher) offer(item domain.Notification) {
	ctx, cancel := context.WithTimeout(context.Background(), queueTimeout)
	defer cancel()

	if err := d.retryQueue.Offer(ctx, item); err != nil {
		metrics.QueueErrors.WithLabelValues("offer").Inc()
		log.Error().Err(err).Int64("id", item.Id).Str("service", item.ServiceId).Msg("could not enqueue message")
	}
}
