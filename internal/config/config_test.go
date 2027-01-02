package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRead_Email(t *testing.T) {
	content := `
events_impl: [http]
email:
  - uri: mail
    sender: hermes@example.com
    host: smtp.example.com:587
    receivers: [me@example.com]
    user_name: hermes
    password: secret
`
	file := filepath.Join(t.TempDir(), "hermes.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

	conf, err := Read(file)
	require.NoError(t, err)
	require.Len(t, conf.Email, 1)
	assert.Equal(t, "hermes@example.com", conf.Email[0].Sender)
	assert.Equal(t, "smtp.example.com:587", conf.Email[0].Host)
	assert.Equal(t, []string{"me@example.com"}, conf.Email[0].Receivers)
}

func TestRead_DedupWindow(t *testing.T) {
	for content, want := range map[string]time.Duration{
		"events_impl: [http]\n":                    5 * time.Minute,
		"events_impl: [http]\ndedup_window: 30s\n": 30 * time.Second,
		"events_impl: [http]\ndedup_window: 0s\n":  0,
	} {
		file := filepath.Join(t.TempDir(), "hermes.yaml")
		require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

		conf, err := Read(file)
		require.NoError(t, err)
		assert.Equal(t, want, conf.DedupWindow, content)
	}
}
