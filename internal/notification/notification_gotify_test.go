package notification

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGotify_Send(t *testing.T) {
	var got map[string]any
	var token string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/message", r.URL.Path)
		token = r.URL.Query().Get("token")
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	gotify, err := NewGotify(server.URL, "secret", server.Client())
	require.NoError(t, err)

	require.NoError(t, gotify.Send(context.Background(), "the subject", "the message"))
	assert.Equal(t, "secret", token)
	assert.Equal(t, "the subject", got["title"])
	assert.Equal(t, "the message", got["message"])
}

func TestGotify_SendErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	gotify, err := NewGotify(server.URL, "secret", server.Client())
	require.NoError(t, err)
	assert.Error(t, gotify.Send(context.Background(), "subject", "message"))
}
