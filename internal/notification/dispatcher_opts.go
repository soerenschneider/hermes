package notification

import (
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

func WithDeadLetterQueue(serviceId string) DispatcherOpts {
	return func(c *NotificationDispatcher) error {
		if len(serviceId) == 0 {
			return errors.New("empty deadletterqueue service provided")
		}

		service, ok := c.providers[serviceId]
		if !ok {
			return fmt.Errorf("invalid service for deadletterqueue: no such service: %q", serviceId)
		}
		log.Info().Msgf("Using service %q as dead letter queue", serviceId)
		c.deadLetterQueue = service
		return nil
	}
}

// WithDeduplication drops notifications identical (service, subject and message) to one
// accepted within window. A window of 0 disables deduplication.
func WithDeduplication(window time.Duration) DispatcherOpts {
	return func(c *NotificationDispatcher) error {
		if window < 0 {
			return fmt.Errorf("invalid deduplication window %v", window)
		}
		if window > 0 {
			c.dedup = newDeduplicator(window)
		}
		return nil
	}
}
