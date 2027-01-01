package main

import (
	"os"
	"path/filepath"
	"testing"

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
