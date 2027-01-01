// Package smtp implements an SMTP event source. Clients authenticate with an x509 client
// certificate (mutual TLS via STARTTLS or implicit TLS), the local part of each recipient
// address selects the notification service, e.g. "telegram@hermes.lan".
package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"path"
	"sync"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/tlsutil"
	"go.uber.org/multierr"
)

const (
	defaultMaxMessageBytes = 1024 * 1024
	defaultMaxRecipients   = 50
	defaultTimeout         = 30 * time.Second
	shutdownTimeout        = 5 * time.Second
)

type SmtpOpts func(s *SmtpServer) error

type SmtpServer struct {
	address     string
	domain      string
	implicitTls bool

	tlsConfig *tls.Config
	// allowedClients are path.Match patterns matched against the client certificate's
	// common name and DNS SANs. If empty, every client with a verified certificate is allowed.
	allowedClients []string

	server  *smtp.Server
	backend *backend
}

// NewSmtp creates an SMTP event source. TLS with client certificate validation is mandatory,
// as client certificates are the only supported means of authentication.
func NewSmtp(address, domain, certFile, keyFile, clientCaFile string, opts ...SmtpOpts) (*SmtpServer, error) {
	if len(address) == 0 {
		return nil, errors.New("empty address provided")
	}
	if len(domain) == 0 {
		return nil, errors.New("empty domain provided")
	}

	keyPair, err := tlsutil.NewKeyPairReloader(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("can not load server certificate: %w", err)
	}

	clientCas, err := tlsutil.CertPoolFromFile(clientCaFile)
	if err != nil {
		return nil, fmt.Errorf("can not load client ca: %w", err)
	}

	s := &SmtpServer{
		address: address,
		domain:  domain,
		tlsConfig: &tls.Config{
			GetCertificate: keyPair.GetCertificate,
			ClientCAs:      clientCas,
			ClientAuth:     tls.RequireAndVerifyClientCert,
			MinVersion:     tls.VersionTLS12,
		},
	}

	var errs error
	for _, opt := range opts {
		errs = multierr.Append(errs, opt(s))
	}
	if errs != nil {
		return nil, errs
	}

	s.backend = &backend{isAllowed: s.isAllowed}
	s.server = smtp.NewServer(s.backend)
	s.server.Addr = address
	s.server.Domain = domain
	s.server.TLSConfig = s.tlsConfig
	s.server.ReadTimeout = defaultTimeout
	s.server.WriteTimeout = defaultTimeout
	s.server.MaxMessageBytes = defaultMaxMessageBytes
	s.server.MaxRecipients = defaultMaxRecipients

	return s, nil
}

func (m *SmtpServer) Listen(ctx context.Context, dispatcher events.Dispatcher, wg *sync.WaitGroup) error {
	wg.Add(1)
	defer wg.Done()

	listener, err := m.listen()
	if err != nil {
		return err
	}

	return m.serve(ctx, dispatcher, listener)
}

func (m *SmtpServer) listen() (net.Listener, error) {
	listener, err := net.Listen("tcp", m.address)
	if err != nil {
		return nil, fmt.Errorf("can not start smtp listener: %w", err)
	}

	if m.implicitTls {
		return tls.NewListener(listener, m.tlsConfig), nil
	}
	return listener, nil
}

func (m *SmtpServer) serve(ctx context.Context, dispatcher events.Dispatcher, listener net.Listener) error {
	m.backend.dispatcher = dispatcher

	log.Info().Str("component", "smtp").Str("address", listener.Addr().String()).Bool("implicit_tls", m.implicitTls).Msg("Starting smtp server event source")
	errChan := make(chan error, 1)
	go func() {
		errChan <- m.server.Serve(listener)
	}()

	select {
	case err := <-errChan:
		if errors.Is(err, smtp.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("smtp server stopped: %w", err)
	case <-ctx.Done():
		log.Info().Str("component", "smtp").Msg("Shutting down smtp server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return m.server.Shutdown(shutdownCtx)
	}
}

// isAllowed reports whether a client certificate identity is allowed to send notifications.
func (m *SmtpServer) isAllowed(names []string) bool {
	if len(m.allowedClients) == 0 {
		return true
	}

	for _, pattern := range m.allowedClients {
		for _, name := range names {
			if ok, _ := path.Match(pattern, name); ok {
				return true
			}
		}
	}
	return false
}

type backend struct {
	dispatcher events.Dispatcher
	isAllowed  func(names []string) bool
}

func (b *backend) NewSession(conn *smtp.Conn) (smtp.Session, error) {
	metrics.SmtpSessions.Inc()
	return &Session{
		conn:       conn,
		dispatcher: b.dispatcher,
		isAllowed:  b.isAllowed,
	}, nil
}
