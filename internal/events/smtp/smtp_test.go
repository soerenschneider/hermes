package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-smtp"
	"github.com/soerenschneider/hermes/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeDispatcher struct {
	mu       sync.Mutex
	accepted []domain.NotificationRequest
	services map[string]bool
}

func (d *fakeDispatcher) Accept(n domain.NotificationRequest, _ string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.accepted = append(d.accepted, n)
	return nil
}

func (d *fakeDispatcher) HasService(serviceId string) bool {
	return d.services[serviceId]
}

func (d *fakeDispatcher) get() []domain.NotificationRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]domain.NotificationRequest(nil), d.accepted...)
}

type testEnv struct {
	addr       string
	ca         *testCa
	dispatcher *fakeDispatcher
}

func startServer(t *testing.T, opts ...SmtpOpts) *testEnv {
	t.Helper()
	ca := newTestCa(t, "test-ca")
	certFile, keyFile := ca.writeServerCert(t)

	server, err := NewSmtp("127.0.0.1:0", "hermes.test", certFile, keyFile, ca.writeCa(t), opts...)
	require.NoError(t, err)

	listener, err := server.listen()
	require.NoError(t, err)

	dispatcher := &fakeDispatcher{services: map[string]bool{"email": true, "telegram": true}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.serve(ctx, dispatcher, listener) }()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})

	return &testEnv{addr: listener.Addr().String(), ca: ca, dispatcher: dispatcher}
}

func (e *testEnv) tlsConfig(cert ...tls.Certificate) *tls.Config {
	return &tls.Config{
		ServerName:   "localhost",
		RootCAs:      e.ca.pool(),
		Certificates: cert,
		MinVersion:   tls.VersionTLS12,
	}
}

const testMessage = "From: root@vm01.lan\r\n" +
	"To: email@hermes.test\r\n" +
	"Subject: Cron <root@vm01> backup\r\n" +
	"\r\n" +
	"backup finished\r\n"

func closeOnCleanup(t *testing.T, c *smtp.Client) {
	t.Helper()
	t.Cleanup(func() { _ = c.Close() })
}

func send(c *smtp.Client, to []string, msg string) error {
	return c.SendMail("root@vm01.lan", to, strings.NewReader(msg))
}

func smtpCode(t *testing.T, err error) int {
	t.Helper()
	var smtpErr *smtp.SMTPError
	require.True(t, errors.As(err, &smtpErr), "expected smtp error, got %v", err)
	return smtpErr.Code
}

func TestSmtp_StartTlsWithClientCert(t *testing.T) {
	env := startServer(t)

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.lan")))
	require.NoError(t, err)
	closeOnCleanup(t, c)

	require.NoError(t, send(c, []string{"email@hermes.test"}, testMessage))
	require.NoError(t, c.Quit())

	got := env.dispatcher.get()
	require.Len(t, got, 1)
	assert.Equal(t, "email", got[0].ServiceId)
	assert.Equal(t, "[vm01.lan] Cron <root@vm01> backup", got[0].Subject)
	assert.Equal(t, "backup finished", got[0].Message)
}

func TestSmtp_ImplicitTls(t *testing.T) {
	env := startServer(t, WithImplicitTls())

	c, err := smtp.DialTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.lan")))
	require.NoError(t, err)
	closeOnCleanup(t, c)

	require.NoError(t, send(c, []string{"email@hermes.test"}, testMessage))
	assert.Len(t, env.dispatcher.get(), 1)
}

func TestSmtp_RejectsWithoutTls(t *testing.T) {
	env := startServer(t)

	c, err := smtp.Dial(env.addr)
	require.NoError(t, err)
	closeOnCleanup(t, c)

	err = c.Mail("root@vm01.lan", nil)
	assert.Equal(t, 530, smtpCode(t, err))
	assert.Empty(t, env.dispatcher.get())
}

func TestSmtp_RejectsWithoutClientCert(t *testing.T) {
	env := startServer(t)

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig())
	if err == nil {
		closeOnCleanup(t, c)
		err = send(c, []string{"email@hermes.test"}, testMessage)
	}
	assert.Error(t, err)
	assert.Empty(t, env.dispatcher.get())
}

func TestSmtp_RejectsUntrustedClientCert(t *testing.T) {
	env := startServer(t)
	otherCa := newTestCa(t, "other-ca")

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(otherCa.clientCert(t, "vm01.lan")))
	if err == nil {
		closeOnCleanup(t, c)
		err = send(c, []string{"email@hermes.test"}, testMessage)
	}
	assert.Error(t, err)
	assert.Empty(t, env.dispatcher.get())
}

func TestSmtp_AllowedClients(t *testing.T) {
	env := startServer(t, WithAllowedClients([]string{"*.prod.lan"}))

	t.Run("allowed via DNS SAN", func(t *testing.T) {
		c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "", "db01.prod.lan")))
		require.NoError(t, err)
		closeOnCleanup(t, c)
		require.NoError(t, send(c, []string{"email@hermes.test"}, testMessage))
	})

	t.Run("not allowed", func(t *testing.T) {
		c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.dev.lan")))
		require.NoError(t, err)
		closeOnCleanup(t, c)
		err = c.Mail("root@vm01.dev.lan", nil)
		assert.Equal(t, 550, smtpCode(t, err))
	})

	got := env.dispatcher.get()
	require.Len(t, got, 1)
	assert.True(t, strings.HasPrefix(got[0].Subject, "[db01.prod.lan] "))
}

func TestSmtp_UnknownServiceRejectedAtRcpt(t *testing.T) {
	env := startServer(t)

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.lan")))
	require.NoError(t, err)
	closeOnCleanup(t, c)

	require.NoError(t, c.Mail("root@vm01.lan", nil))
	err = c.Rcpt("unknown@hermes.test", nil)
	assert.Equal(t, 550, smtpCode(t, err))
}

func TestSmtp_MultipleRecipientsAndMessages(t *testing.T) {
	env := startServer(t)

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.lan")))
	require.NoError(t, err)
	closeOnCleanup(t, c)

	// duplicate recipients are only notified once
	require.NoError(t, send(c, []string{"email@hermes.test", "telegram@hermes.test", "email@hermes.test"}, testMessage))
	require.NoError(t, c.Reset())
	require.NoError(t, send(c, []string{"telegram@hermes.test"}, testMessage))
	require.NoError(t, c.Quit())

	var services []string
	for _, n := range env.dispatcher.get() {
		services = append(services, n.ServiceId)
	}
	assert.Equal(t, []string{"email", "telegram", "telegram"}, services)
}

func TestSmtp_QuotedPrintableBody(t *testing.T) {
	env := startServer(t)

	c, err := smtp.DialStartTLS(env.addr, env.tlsConfig(env.ca.clientCert(t, "vm01.lan")))
	require.NoError(t, err)
	closeOnCleanup(t, c)

	msg := "Subject: =?UTF-8?Q?Gr=C3=BC=C3=9Fe?=\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"Sch=C3=B6ne Gr=C3=BC=C3=9Fe\r\n"
	require.NoError(t, send(c, []string{"email@hermes.test"}, msg))

	got := env.dispatcher.get()
	require.Len(t, got, 1)
	assert.Equal(t, "[vm01.lan] Grüße", got[0].Subject)
	assert.Equal(t, "Schöne Grüße", got[0].Message)
}

func TestNewSmtp_InvalidConfig(t *testing.T) {
	ca := newTestCa(t, "test-ca")
	certFile, keyFile := ca.writeServerCert(t)
	caFile := ca.writeCa(t)

	_, err := NewSmtp("127.0.0.1:0", "hermes.test", certFile, keyFile, "/does/not/exist")
	assert.Error(t, err)

	_, err = NewSmtp("127.0.0.1:0", "hermes.test", certFile, "/does/not/exist", caFile)
	assert.Error(t, err)

	_, err = NewSmtp("127.0.0.1:0", "hermes.test", certFile, keyFile, caFile, WithAllowedClients([]string{"[invalid"}))
	assert.Error(t, err)
}
