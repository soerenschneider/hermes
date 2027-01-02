package notification

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedRequest struct {
	method string
	header http.Header
	body   string
}

func webhookServer(t *testing.T, status int) (*httptest.Server, chan capturedRequest) {
	t.Helper()
	captured := make(chan capturedRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured <- capturedRequest{method: r.Method, header: r.Header.Clone(), body: string(body)}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, captured
}

func TestWebhook_DefaultBody(t *testing.T) {
	srv, captured := webhookServer(t, http.StatusNoContent)
	w, err := NewWebhook(srv.URL, srv.Client())
	require.NoError(t, err)

	// characters that break naive string templating must arrive intact
	subject, message := `disk "full"`, "line1\nline2 \\ {}"
	require.NoError(t, w.Send(context.Background(), subject, message))

	got := <-captured
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, "application/json", got.header.Get("Content-Type"))
	var decoded map[string]string
	require.NoError(t, json.Unmarshal([]byte(got.body), &decoded))
	assert.Equal(t, map[string]string{"subject": subject, "message": message}, decoded)
}

func TestWebhook_Options(t *testing.T) {
	srv, captured := webhookServer(t, http.StatusOK)
	w, err := NewWebhook(srv.URL+"/hook", srv.Client(),
		WithMethod("put"),
		WithHeaders(map[string]string{"Content-Type": "text/plain", "X-Priority": "high"}),
		WithBearerToken("s3cret"),
		WithBodyTemplate(`{{ .Subject }}: {{ .Message }}`),
	)
	require.NoError(t, err)
	require.NoError(t, w.Send(context.Background(), "backup", "done"))

	got := <-captured
	assert.Equal(t, http.MethodPut, got.method)
	assert.Equal(t, "text/plain", got.header.Get("Content-Type"))
	assert.Equal(t, "high", got.header.Get("X-Priority"))
	assert.Equal(t, "Bearer s3cret", got.header.Get("Authorization"))
	assert.Equal(t, "backup: done", got.body)
}

func TestWebhook_ErrorStatus(t *testing.T) {
	srv, _ := webhookServer(t, http.StatusBadGateway)
	w, err := NewWebhook(srv.URL, srv.Client())
	require.NoError(t, err)
	assert.ErrorContains(t, w.Send(context.Background(), "s", "m"), "502")
}

func TestNewWebhook_Invalid(t *testing.T) {
	client := http.DefaultClient
	for name, build := range map[string]func() (*Webhook, error){
		"no scheme":   func() (*Webhook, error) { return NewWebhook("example.com/hook", client) },
		"unsupported": func() (*Webhook, error) { return NewWebhook("ftp://example.com", client) },
		"bad template": func() (*Webhook, error) {
			return NewWebhook("https://example.com", client, WithBodyTemplate("{{ .Subject"))
		},
		"unknown field": func() (*Webhook, error) {
			return NewWebhook("https://example.com", client, WithBodyTemplate("{{ .Title }}"))
		},
		"unknown method": func() (*Webhook, error) { return NewWebhook("https://example.com", client, WithMethod("DELETE")) },
		"no client":      func() (*Webhook, error) { return NewWebhook("https://example.com", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := build()
			assert.Error(t, err)
		})
	}
}
