package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/soerenschneider/hermes/internal/config"
	"github.com/soerenschneider/hermes/internal/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReturnValueOrFileContent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(file, []byte("s3cret\n"), 0o600))

	got, err := returnValueOrFileContent("", file)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", got, "trailing newline must be trimmed")

	got, err = returnValueOrFileContent("inline", file)
	require.NoError(t, err)
	assert.Equal(t, "inline", got, "value takes precedence over file")

	_, err = returnValueOrFileContent("", filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, err)
}

func TestSmtpAuthHost(t *testing.T) {
	assert.Equal(t, "smtp.example.com", smtpAuthHost("smtp.example.com:587"))
	assert.Equal(t, "smtp.example.com", smtpAuthHost("smtp.example.com"))
	assert.Equal(t, "::1", smtpAuthHost("[::1]:25"))
}

func TestBuildWebhooks(t *testing.T) {
	received := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- r.Header.Get("Authorization") + " " + string(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("tk_123\n"), 0o600))

	content := fmt.Sprintf(`
events_impl: [http]
webhook:
  - uri: ntfy
    url: %s
    bearer_token_file: %s
    body_template: '{"topic": "alerts", "title": {{ json .Subject }}, "message": {{ json .Message }}}'
`, srv.URL, tokenFile)
	file := filepath.Join(dir, "hermes.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

	conf, err := config.Read(file)
	require.NoError(t, err)
	require.NoError(t, validation.Validate(conf))

	providers, err := buildProviders(conf)
	require.NoError(t, err)
	require.Contains(t, providers, "ntfy")

	require.NoError(t, providers["ntfy"].Send(context.Background(), "backup", "done"))
	assert.Equal(t, `Bearer tk_123 {"topic": "alerts", "title": "backup", "message": "done"}`, <-received)
}

func TestBuildWebhooks_InvalidConfig(t *testing.T) {
	for name, conf := range map[string]config.WebhookConf{
		"token and file": {ServiceUri: "a", Url: "https://example.com", BearerToken: "x", BearerTokenFile: "/etc/hosts"},
		"not http":       {ServiceUri: "a", Url: "ftp://example.com"},
		"bad method":     {ServiceUri: "a", Url: "https://example.com", Method: "GET"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Error(t, validation.Validate(conf))
		})
	}
}
