package smtp

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"

	"github.com/emersion/go-smtp"
	"github.com/go-playground/validator/v10"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/notification"
)

// ServiceChecker is optionally implemented by a dispatcher so unknown services can be
// rejected early, at RCPT time.
type ServiceChecker interface {
	HasService(serviceId string) bool
}

var (
	errTlsRequired = &smtp.SMTPError{
		Code:         530,
		EnhancedCode: smtp.EnhancedCode{5, 7, 0},
		Message:      "Must issue a STARTTLS command first",
	}
	errClientCertRequired = &smtp.SMTPError{
		Code:         530,
		EnhancedCode: smtp.EnhancedCode{5, 7, 0},
		Message:      "A valid client certificate is required",
	}
	errClientNotAllowed = &smtp.SMTPError{
		Code:         550,
		EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message:      "Client certificate is not allowed to send notifications",
	}
	errNoSender = &smtp.SMTPError{
		Code:         503,
		EnhancedCode: smtp.EnhancedCode{5, 5, 1},
		Message:      "MAIL command required first",
	}
	errInvalidMessage = &smtp.SMTPError{
		Code:         554,
		EnhancedCode: smtp.EnhancedCode{5, 6, 0},
		Message:      "Message can not be parsed",
	}
	errTemporary = &smtp.SMTPError{
		Code:         451,
		EnhancedCode: smtp.EnhancedCode{4, 3, 0},
		Message:      "Could not accept notification, try again later",
	}
)

type Session struct {
	conn       *smtp.Conn
	dispatcher events.Dispatcher
	isAllowed  func(names []string) bool

	// client is the verified identity of the client certificate, empty if not yet authorized
	client string

	from     string
	services []string
}

// authorize checks the client certificate of the connection. It runs at MAIL time, because
// with STARTTLS the TLS handshake happens after the session has been created.
func (s *Session) authorize() error {
	if len(s.client) > 0 {
		return nil
	}

	state, ok := s.conn.TLSConnectionState()
	if !ok {
		return errTlsRequired
	}

	// the TLS config requires and verifies client certificates, check anyway to fail closed
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		metrics.SmtpAuthFailure.Inc()
		return errClientCertRequired
	}

	leaf := state.PeerCertificates[0]
	names := certNames(leaf)
	if len(names) == 0 || !s.isAllowed(names) {
		metrics.SmtpAuthFailure.Inc()
		log.Warn().Str("component", "smtp").Strs("names", names).Msg("client certificate not allowed")
		return errClientNotAllowed
	}

	s.client = names[0]
	return nil
}

// certNames returns the common name followed by the DNS SANs of a certificate.
func certNames(cert *x509.Certificate) []string {
	var names []string
	if len(cert.Subject.CommonName) > 0 {
		names = append(names, cert.Subject.CommonName)
	}
	for _, name := range cert.DNSNames {
		if name != cert.Subject.CommonName {
			names = append(names, name)
		}
	}
	return names
}

func (s *Session) Mail(from string, _ *smtp.MailOptions) error {
	if err := s.authorize(); err != nil {
		return err
	}
	s.from = from
	return nil
}

func (s *Session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if len(s.client) == 0 {
		return errNoSender
	}

	serviceId := extractServiceId(to)
	if checker, ok := s.dispatcher.(ServiceChecker); ok && !checker.HasService(serviceId) {
		return &smtp.SMTPError{
			Code:         550,
			EnhancedCode: smtp.EnhancedCode{5, 1, 1},
			Message:      fmt.Sprintf("No such service %q", serviceId),
		}
	}

	for _, svc := range s.services {
		if svc == serviceId {
			return nil
		}
	}
	s.services = append(s.services, serviceId)
	return nil
}

func (s *Session) Data(r io.Reader) error {
	if len(s.client) == 0 || len(s.services) == 0 {
		return errNoSender
	}

	msg, err := mail.ReadMessage(r)
	if err != nil {
		metrics.NotificationGarbageData.WithLabelValues("smtp").Inc()
		return errInvalidMessage
	}

	subject := decodeHeader(msg.Header.Get("Subject"))
	body, err := decodeBody(msg.Header, msg.Body)
	if err != nil {
		metrics.NotificationGarbageData.WithLabelValues("smtp").Inc()
		log.Warn().Err(err).Str("component", "smtp").Str("client", s.client).Msg("could not decode message body")
		return errInvalidMessage
	}

	// drain the rest of the message, the reader must be consumed before Data returns
	_, _ = io.Copy(io.Discard, r)

	if len(body) == 0 {
		body = "(empty message)"
	}

	for _, serviceId := range s.services {
		req := domain.NotificationRequest{
			ServiceId: serviceId,
			// prefix the verified identity: unlike the From header, it can not be spoofed
			Subject: strings.TrimSpace(fmt.Sprintf("[%s] %s", s.client, subject)),
			Message: body,
		}

		if err := s.dispatcher.Accept(req, "smtp"); err != nil {
			log.Error().Err(err).Str("component", "smtp").Str("client", s.client).Str("service", serviceId).Msg("could not accept notification")
			var validationErr validator.ValidationErrors
			if errors.As(err, &validationErr) {
				return errInvalidMessage
			}
			if errors.Is(err, notification.ErrServiceNotFound) {
				return &smtp.SMTPError{
					Code:         550,
					EnhancedCode: smtp.EnhancedCode{5, 1, 1},
					Message:      fmt.Sprintf("No such service %q", serviceId),
				}
			}
			return errTemporary
		}
		metrics.AcceptedNotifications.WithLabelValues("smtp").Inc()
	}

	log.Info().Str("component", "smtp").Str("client", s.client).Str("from", s.from).Strs("services", s.services).Msg("Accepted notification via smtp")
	return nil
}

// Reset discards the current message, the client stays authorized.
func (s *Session) Reset() {
	s.from = ""
	s.services = nil
}

func (s *Session) Logout() error {
	return nil
}

func extractServiceId(to string) string {
	localPart, _, _ := strings.Cut(to, "@")
	return localPart
}
