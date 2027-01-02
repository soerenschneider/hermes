package main

import (
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/nikoksr/notify/service/mail"
	"github.com/nikoksr/notify/service/telegram"
	"github.com/soerenschneider/hermes/internal/config"
	"github.com/soerenschneider/hermes/internal/notification"
	"go.uber.org/multierr"
)

var defaultHttpClient = retryablehttp.NewClient().HTTPClient

func buildProviders(conf *config.Config) (map[string]notification.NotificationProvider, error) {
	ret := make(map[string]notification.NotificationProvider)

	var errs error
	errs = multierr.Append(errs, buildGotify(conf, ret))
	errs = multierr.Append(errs, buildAwtrix(conf, ret))
	errs = multierr.Append(errs, buildTelegram(conf, ret))
	errs = multierr.Append(errs, buildEmail(conf, ret))
	errs = multierr.Append(errs, buildWebhooks(conf, ret))
	return ret, errs
}

func buildGotify(conf *config.Config, n map[string]notification.NotificationProvider) error {
	var errs error
	for _, t := range conf.Gotify {
		token, err := returnValueOrFileContent(t.Token, t.TokenFile)
		if err != nil {
			errs = multierr.Append(errs, err)
			continue
		}

		gotify, err := notification.NewGotify(t.GotifyAddr, token, defaultHttpClient)
		if err != nil {
			errs = multierr.Append(errs, fmt.Errorf("can not build gotify notifier: %w", err))
			continue
		}

		_, ok := n[t.ServiceUri]
		if ok {
			errs = multierr.Append(errs, fmt.Errorf("not adding gotify notification: serviceUri %s already registed", t.ServiceUri))
			continue
		}
		n[t.ServiceUri] = gotify
	}

	return errs
}

func buildAwtrix(conf *config.Config, n map[string]notification.NotificationProvider) error {
	var errs error
	for _, t := range conf.Awtrix {
		awtrix, err := notification.NewAwtrix(t.Addr, defaultHttpClient)
		if err != nil {
			errs = multierr.Append(errs, fmt.Errorf("can not build awtrix notififer: %w", err))
			continue
		}

		_, ok := n[t.ServiceUri]
		if ok {
			errs = multierr.Append(errs, fmt.Errorf("not adding awtrix notification: serviceUri %q already registed", t.ServiceUri))
			continue
		}
		n[t.ServiceUri] = awtrix
	}

	return errs
}

func buildTelegram(conf *config.Config, n map[string]notification.NotificationProvider) error {
	var errs error
	for _, t := range conf.Telegram {
		token, err := returnValueOrFileContent(t.Token, t.TokenFile)
		if err != nil {
			errs = multierr.Append(errs, err)
			continue
		}

		telegram, err := telegram.New(token)
		if err != nil {
			errs = multierr.Append(errs, fmt.Errorf("can not build telegram notififer: %w", err))
			continue
		}
		telegram.AddReceivers(t.Receivers...)

		_, ok := n[t.ServiceUri]
		if ok {
			errs = multierr.Append(errs, fmt.Errorf("not adding telegram notification: serviceUri %s already registed", t.ServiceUri))
			continue
		}
		n[t.ServiceUri] = telegram
	}

	return errs
}

func buildEmail(conf *config.Config, n map[string]notification.NotificationProvider) error {
	var errs error
	for _, e := range conf.Email {
		userName, err := returnValueOrFileContent(e.UserName, e.UserNameFile)
		if err != nil {
			errs = multierr.Append(errs, err)
			continue
		}

		password, err := returnValueOrFileContent(e.Password, e.PasswordFile)
		if err != nil {
			errs = multierr.Append(errs, err)
			continue
		}

		mail := mail.New(e.Sender, e.Host)
		mail.AuthenticateSMTP("", userName, password, smtpAuthHost(e.Host))
		mail.AddReceivers(e.Receivers...)
		_, ok := n[e.ServiceUri]
		if ok {
			errs = multierr.Append(errs, fmt.Errorf("not adding email notification: serviceUri %s already registed", e.ServiceUri))
			continue
		}
		n[e.ServiceUri] = mail
	}

	return errs
}

func buildWebhooks(conf *config.Config, n map[string]notification.NotificationProvider) error {
	var errs error
	for _, w := range conf.Webhook {
		opts := []notification.WebhookOpts{notification.WithHeaders(w.Headers)}
		if w.Method != "" {
			opts = append(opts, notification.WithMethod(w.Method))
		}
		if w.BodyTemplate != "" {
			opts = append(opts, notification.WithBodyTemplate(w.BodyTemplate))
		}
		if w.BearerToken != "" || w.BearerTokenFile != "" {
			token, err := returnValueOrFileContent(w.BearerToken, w.BearerTokenFile)
			if err != nil {
				errs = multierr.Append(errs, err)
				continue
			}
			opts = append(opts, notification.WithBearerToken(token))
		}

		webhook, err := notification.NewWebhook(w.Url, defaultHttpClient, opts...)
		if err != nil {
			errs = multierr.Append(errs, fmt.Errorf("can not build webhook notifier %q: %w", w.ServiceUri, err))
			continue
		}

		if _, ok := n[w.ServiceUri]; ok {
			errs = multierr.Append(errs, fmt.Errorf("not adding webhook notification: serviceUri %q already registered", w.ServiceUri))
			continue
		}
		n[w.ServiceUri] = webhook
	}

	return errs
}

// returnValueOrFileContent returns val if it is set, otherwise the content of file.
// Surrounding whitespace is trimmed from the file content, as secret files usually
// end with a newline that would otherwise become part of the secret.
func returnValueOrFileContent(val, file string) (string, error) {
	if len(val) > 0 {
		return val, nil
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// smtpAuthHost returns the host part of an SMTP address ("host:port"), which is
// what net/smtp's PlainAuth compares against the server's name.
func smtpAuthHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
