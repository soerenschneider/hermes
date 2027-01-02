package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"text/template"
)

// DefaultWebhookBody is sent when no body template is configured.
const DefaultWebhookBody = `{"subject": {{ json .Subject }}, "message": {{ json .Message }}}`

// Webhook sends notifications to an arbitrary HTTP endpoint, with the body rendered
// from a text/template that has .Subject and .Message.
type Webhook struct {
	url     string
	method  string
	headers http.Header
	body    *template.Template
	client  HttpClient
}

type WebhookOpts func(*Webhook) error

var templateFuncs = template.FuncMap{
	// json renders a value as a JSON literal, e.g. a quoted and escaped string
	"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	},
}

func NewWebhook(endpoint string, client HttpClient, opts ...WebhookOpts) (*Webhook, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid webhook url %q", endpoint)
	}

	if client == nil {
		return nil, errors.New("no http client provided")
	}

	w := &Webhook{
		url:     endpoint,
		method:  http.MethodPost,
		headers: http.Header{},
		client:  client,
	}
	w.headers.Set("Content-Type", "application/json")

	if err := WithBodyTemplate(DefaultWebhookBody)(w); err != nil {
		return nil, err
	}

	for _, opt := range opts {
		if err := opt(w); err != nil {
			return nil, err
		}
	}

	return w, w.checkTemplate()
}

func WithMethod(method string) WebhookOpts {
	return func(w *Webhook) error {
		switch method = strings.ToUpper(method); method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			w.method = method
			return nil
		default:
			return fmt.Errorf("unsupported webhook method %q", method)
		}
	}
}

// WithHeaders sets request headers, replacing defaults such as Content-Type.
func WithHeaders(headers map[string]string) WebhookOpts {
	return func(w *Webhook) error {
		for key, value := range headers {
			w.headers.Set(key, value)
		}
		return nil
	}
}

func WithBearerToken(token string) WebhookOpts {
	return func(w *Webhook) error {
		if token == "" {
			return errors.New("empty bearer token")
		}
		w.headers.Set("Authorization", "Bearer "+token)
		return nil
	}
}

func WithBodyTemplate(body string) WebhookOpts {
	return func(w *Webhook) error {
		tmpl, err := template.New("body").Funcs(templateFuncs).Option("missingkey=error").Parse(body)
		if err != nil {
			return fmt.Errorf("invalid webhook body template: %w", err)
		}
		w.body = tmpl
		return nil
	}
}

func (w *Webhook) Send(ctx context.Context, subject, message string) error {
	var body bytes.Buffer
	data := struct{ Subject, Message string }{Subject: subject, Message: message}
	if err := w.body.Execute(&body, data); err != nil {
		return fmt.Errorf("can not render webhook body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, w.method, w.url, &body)
	if err != nil {
		return err
	}
	req.Header = w.headers.Clone()

	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook returned status code %d", resp.StatusCode)
	}
	return nil
}

// checkTemplate renders the body template with sample values, to catch errors such as
// unknown fields at startup instead of at the first notification.
func (w *Webhook) checkTemplate() error {
	data := struct{ Subject, Message string }{Subject: "subject", Message: "message"}
	if err := w.body.Execute(io.Discard, data); err != nil {
		return fmt.Errorf("invalid webhook body template: %w", err)
	}
	return nil
}
