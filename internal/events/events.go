package events

import (
	"context"

	"github.com/soerenschneider/hermes/internal/domain"
)

type Dispatcher interface {
	Accept(notification domain.NotificationRequest, eventSource string) error
}

type EventSource interface {
	// Listen consumes events until ctx is cancelled. It returns once the source has stopped
	// calling the dispatcher.
	Listen(ctx context.Context, dispatcher Dispatcher) error
}
