package smtp

import (
	"net/mail"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decode(t *testing.T, raw string) (string, error) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	require.NoError(t, err)
	return decodeBody(msg.Header, msg.Body)
}

func TestDecodeBody(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{
			name: "plain without content type",
			raw:  "Subject: x\r\n\r\nhello\r\nworld\r\n",
			want: "hello\nworld",
		},
		{
			name: "base64",
			raw:  "Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\naGVsbG8g\r\nd29ybGQ=\r\n",
			want: "hello world",
		},
		{
			name: "multipart alternative prefers text/plain",
			raw: "Content-Type: multipart/alternative; boundary=b\r\n\r\n" +
				"--b\r\nContent-Type: text/html\r\n\r\n<p>html</p>\r\n" +
				"--b\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nplain =C3=A4\r\n" +
				"--b--\r\n",
			want: "plain ä",
		},
		{
			name: "multipart mixed with attachment and nested alternative",
			raw: "Content-Type: multipart/mixed; boundary=outer\r\n\r\n" +
				"--outer\r\nContent-Type: multipart/alternative; boundary=inner\r\n\r\n" +
				"--inner\r\nContent-Type: text/plain\r\n\r\nnested text\r\n" +
				"--inner--\r\n" +
				"--outer\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: base64\r\n\r\nAAAA\r\n" +
				"--outer--\r\n",
			want: "nested text",
		},
		{
			name: "html only falls back to html",
			raw: "Content-Type: multipart/alternative; boundary=b\r\n\r\n" +
				"--b\r\nContent-Type: text/html\r\n\r\n<p>html</p>\r\n" +
				"--b--\r\n",
			want: "<p>html</p>",
		},
		{
			name:    "no text part",
			raw:     "Content-Type: application/octet-stream\r\n\r\nAAAA\r\n",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decode(t, tt.raw)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
