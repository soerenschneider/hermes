package rabbitmq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/go-playground/validator/v10"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/notification"
	"go.uber.org/multierr"
)

type RabbitMqConnection struct {
	BrokerHost string
	Port       int
	Username   string
	Password   string
	Vhost      string
	UseSsl     bool

	CertFile string
	KeyFile  string
}

type RabbitMqEventListener struct {
	connection   RabbitMqConnection
	queueName    string
	consumerName string
}

type RabbitMqOpts func(listener *RabbitMqEventListener) error

func New(conn RabbitMqConnection, queueName string, opts ...RabbitMqOpts) (*RabbitMqEventListener, error) {
	ret := &RabbitMqEventListener{
		connection:   conn,
		queueName:    queueName,
		consumerName: "hermes",
	}

	var errs error
	for _, opt := range opts {
		if err := opt(ret); err != nil {
			errs = multierr.Append(errs, err)
		}
	}

	return ret, errs
}

func (e *RabbitMqEventListener) buildConnectionString() string {
	protocol := "amqp"
	if e.connection.UseSsl {
		protocol = "amqps"
	}

	if len(e.connection.CertFile) > 0 && len(e.connection.KeyFile) > 0 {
		return fmt.Sprintf("amqps://%s:%d%s", e.connection.BrokerHost, e.connection.Port, e.connection.Vhost)
	}

	return fmt.Sprintf("%s://%s:%s@%s:%d%s", protocol, e.connection.Username, e.connection.Password, e.connection.BrokerHost, e.connection.Port, e.connection.Vhost)
}

func (e *RabbitMqEventListener) Listen(ctx context.Context, dispatcher events.Dispatcher) error {
	// never stop retrying transient errors: the default MaxElapsedTime (15m) is measured
	// from the start of RetryNotify, so a connection that drops after more than 15 minutes
	// would otherwise make the listener give up immediately. The context ends the wait for
	// the next reconnect attempt on shutdown.
	impl := backoff.WithContext(backoff.NewExponentialBackOff(backoff.WithMaxElapsedTime(0)), ctx)
	operation := func() error {
		err := e.listen(ctx, dispatcher)
		if err != nil {
			log.Error().Str("component", "rabbitmq").Err(err).Msg("error while listening on rabbitmq events")
			var amqpErr *amqp.Error
			if errors.As(err, &amqpErr) {
				metrics.RabbitMqErrors.WithLabelValues(strconv.Itoa(amqpErr.Code)).Inc()
				if amqpErr.Code == 401 || amqpErr.Code == 403 {
					return backoff.Permanent(amqpErr)
				}
			}
		}

		if ctx.Err() != nil {
			return backoff.Permanent(err)
		}

		return err
	}
	notify := func(err error, d time.Duration) {
		log.Error().Err(err).Str("component", "rabbitmq").Msgf("Error after %v", d)
	}

	// retries until the error is permanent or ctx is cancelled
	if err := backoff.RetryNotify(operation, impl, notify); err != nil && ctx.Err() == nil {
		return fmt.Errorf("giving up listening on rabbitmq: %w", err)
	}

	log.Debug().Str("component", "rabbitmq").Msg("Packing up")
	return nil
}

func (e *RabbitMqEventListener) listen(ctx context.Context, dispatcher events.Dispatcher) error {
	conn, err := amqp.Dial(e.buildConnectionString())
	if err != nil {
		return err
	}
	defer conn.Close()
	conNotify := conn.NotifyClose(make(chan *amqp.Error, 1))

	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	chNotify := ch.NotifyClose(make(chan *amqp.Error, 1))

	msgs, err := ch.Consume(
		e.queueName,
		e.consumerName,
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return backoff.Permanent(err)
	}

	log.Info().Str("component", "rabbitmq").Msg("Listening for messages...")
	for {
		select {
		case err := <-conNotify:
			log.Warn().Err(err).Str("component", "rabbitmq").Msg("connection closed")
			metrics.RabbitMqDisconnects.WithLabelValues("connection").Inc()
			return err
		case err := <-chNotify:
			log.Warn().Err(err).Str("component", "rabbitmq").Msg("channel closed")
			metrics.RabbitMqDisconnects.WithLabelValues("channel").Inc()
			return err
		case r, ok := <-msgs:
			if !ok {
				return errors.New("delivery channel closed")
			}
			log.Debug().Str("component", "rabbitmq").Msg("received message")
			// handled inline, not in a goroutine: Listen must not return while messages
			// are still being handed to the dispatcher. Accept only buffers, so it is fast.
			e.handleMessage(r, dispatcher)
		case <-ctx.Done():
			log.Debug().Str("component", "rabbitmq").Msg("context done")
			return nil
		}
	}
}

func (e *RabbitMqEventListener) handleMessage(msg amqp.Delivery, dispatcher events.Dispatcher) {
	req := domain.NotificationRequest{}
	if err := json.Unmarshal(msg.Body, &req); err != nil {
		metrics.NotificationGarbageData.WithLabelValues("rabbitmq").Inc()
		log.Error().Err(err).Str("component", "rabbitmq").Msg("could not decode message, rejecting it")
		e.settle(msg.Reject(false))
		return
	}

	if err := dispatcher.Accept(req, "rabbitmq"); err != nil {
		log.Error().Err(err).Str("component", "rabbitmq").Msg("could not dispatch message")
		// invalid or undeliverable messages will never succeed, everything else is retried
		var validationErrs validator.ValidationErrors
		requeue := !errors.As(err, &validationErrs) && !errors.Is(err, notification.ErrServiceNotFound)
		e.settle(msg.Nack(false, requeue))
		return
	}

	metrics.AcceptedNotifications.WithLabelValues("rabbitmq").Inc()
	e.settle(msg.Ack(false))
}

// settle records a failed ack, nack or reject. Retrying is pointless: the channel is
// gone, and the broker redelivers unacknowledged messages on the next connection.
func (e *RabbitMqEventListener) settle(err error) {
	if err != nil {
		metrics.RabbitMqErrors.WithLabelValues("ack").Inc()
		log.Error().Err(err).Str("component", "rabbitmq").Msg("could not acknowledge message")
	}
}
