package http

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/notification"
	"github.com/soerenschneider/hermes/internal/tlsutil"
	"gitlab.com/tanna.dev/openapi-doc-http-handler/elements"
	"go.uber.org/multierr"
)

const shutdownTimeout = 10 * time.Second

type HttpServer struct {
	address    string
	dispatcher events.Dispatcher

	// optional
	certFile string
	keyFile  string

	clientCaCertFile string
}

func (s *HttpServer) SendNotification(_ context.Context, request SendNotificationRequestObject) (SendNotificationResponseObject, error) {
	if request.Body == nil {
		return SendNotification400JSONResponse{Error: "empty body"}, nil
	}

	msg := domain.NotificationRequest{
		ServiceId: request.Body.ServiceId,
		Subject:   request.Body.Subject,
		Message:   request.Body.Message,
	}

	status, text := acceptStatus(s.dispatcher.Accept(msg, "http"))
	switch status {
	case statusAccepted:
		return SendNotification200Response{}, nil
	case statusBadRequest:
		return SendNotification400JSONResponse{Error: text}, nil
	case statusUnavailable:
		return SendNotification503JSONResponse{UnavailableJSONResponse{Error: text}}, nil
	case statusInternalError:
		return SendNotification500JSONResponse{}, nil
	}
	return nil, fmt.Errorf("unexpected accept result %d", status)
}

type acceptResult int

const (
	statusAccepted acceptResult = iota
	statusBadRequest
	statusUnavailable
	statusInternalError
)

// acceptStatus maps the dispatcher's answer to a response class and an error text.
func acceptStatus(err error) (acceptResult, string) {
	var validationErrs validator.ValidationErrors
	switch {
	case err == nil:
		return statusAccepted, ""
	case errors.As(err, &validationErrs):
		return statusBadRequest, "validation error"
	case errors.Is(err, notification.ErrServiceNotFound):
		return statusBadRequest, "service_id not found"
	case errors.Is(err, notification.ErrShuttingDown):
		return statusUnavailable, "shutting down, retry later"
	default:
		return statusInternalError, "internal error"
	}
}

type HttpServerOpts func(*HttpServer) error

func New(address string, opts ...HttpServerOpts) (*HttpServer, error) {
	if len(address) == 0 {
		return nil, errors.New("empty address provided")
	}

	w := &HttpServer{
		address: address,
	}

	var errs error
	for _, opt := range opts {
		if err := opt(w); err != nil {
			errs = multierr.Append(errs, err)
		}
	}

	return w, errs
}

func (s *HttpServer) IsTLSConfigured() bool {
	return len(s.certFile) > 0 && len(s.keyFile) > 0
}

func (s *HttpServer) Listen(ctx context.Context, dispatcher events.Dispatcher) error {
	log.Info().Msgf("Starting http server event source, listening on %q", s.address)

	s.dispatcher = dispatcher

	handler, err := s.getOpenApiHandler()
	if err != nil {
		return err
	}

	tlsConfig, err := s.getTlsConf()
	if err != nil {
		return err
	}

	server := http.Server{
		Addr:              s.address,
		Handler:           handler,
		ReadTimeout:       3 * time.Second,
		ReadHeaderTimeout: 3 * time.Second,
		WriteTimeout:      3 * time.Second,
		IdleTimeout:       30 * time.Second,
		TLSConfig:         tlsConfig,
	}

	errChan := make(chan error, 1)
	go func() {
		var err error
		if tlsConfig != nil {
			// certificates are supplied via tlsConfig.GetCertificate
			err = server.ListenAndServeTLS("", "")
		} else {
			err = server.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errChan <- fmt.Errorf("can not start webhook server: %w", err)
		}
	}()

	select {
	case <-ctx.Done():
		log.Info().Msg("Stopping http server")
		// ctx is already cancelled: give in-flight requests time to finish
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errChan:
		return err
	}
}

func (s *HttpServer) getTlsConf() (*tls.Config, error) {
	if !s.IsTLSConfigured() {
		return nil, nil
	}

	tlsConfig := &tls.Config{
		GetCertificate: s.getCertificate,
		MinVersion:     tls.VersionTLS13,
	}

	if len(s.clientCaCertFile) > 0 {
		caPool, err := tlsutil.CertPoolFromFile(s.clientCaCertFile)
		if err != nil {
			return nil, err
		}
		tlsConfig.ClientCAs = caPool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return tlsConfig, nil
}

func (s *HttpServer) getCertificate(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
	log.Info().Msg("Reading TLS certs")
	if len(s.certFile) == 0 || len(s.keyFile) == 0 {
		return nil, errors.New("no client certificates defined")
	}

	certificate, err := tls.LoadX509KeyPair(s.certFile, s.keyFile)
	if err != nil {
		log.Error().Err(err).Msg("user-defined client certificates could not be loaded")
	}
	return &certificate, err
}

func (s *HttpServer) getOpenApiHandler() (http.Handler, error) {
	// add a mux that serves /docs
	swagger, err := GetSwagger()
	if err != nil {
		return nil, err
	}

	docs, err := elements.NewHandler(swagger, err)
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("/docs", docs)
	mux.HandleFunc("/health", func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(200)
	})

	options := StdHTTPServerOptions{
		Middlewares: []MiddlewareFunc{},
		BaseRouter:  mux,
	}

	strictHandler := NewStrictHandler(s, nil)
	return HandlerWithOptions(strictHandler, options), nil
}
