package smtp

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
)

const maxMultipartDepth = 5

var errNoTextPart = errors.New("message contains no text part")

// header is implemented by both mail.Header and textproto.MIMEHeader.
type header interface {
	Get(key string) string
}

var wordDecoder = &mime.WordDecoder{}

// decodeHeader decodes RFC 2047 encoded words, e.g. "=?UTF-8?Q?...?=".
func decodeHeader(value string) string {
	decoded, err := wordDecoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

// decodeBody returns the text of a message. For multipart messages the first text/plain
// part is used, falling back to the first other text/* part. Transfer encodings
// (quoted-printable, base64) are decoded. Charsets other than UTF-8 are not converted.
func decodeBody(h header, body io.Reader) (string, error) {
	text, err := decodePart(h, body, 0)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), nil
}

func decodePart(h header, body io.Reader, depth int) (string, error) {
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		// missing or broken Content-Type: RFC 2045 defaults to text/plain
		mediaType = "text/plain"
	}

	if !strings.HasPrefix(mediaType, "multipart/") {
		if !strings.HasPrefix(mediaType, "text/") {
			return "", errNoTextPart
		}
		data, err := io.ReadAll(transferDecoder(h, body))
		return string(data), err
	}

	if depth >= maxMultipartDepth {
		return "", errors.New("multipart nesting too deep")
	}
	boundary := params["boundary"]
	if len(boundary) == 0 {
		return "", errors.New("multipart message without boundary")
	}
	return decodeMultipart(multipart.NewReader(body, boundary), depth)
}

// decodeMultipart returns the first text/plain (or nested multipart) part, falling back to
// the first other text/* part.
func decodeMultipart(reader *multipart.Reader, depth int) (string, error) {
	var fallback string
	foundFallback := false
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}

		text, err := decodePart(textproto.MIMEHeader(part.Header), part, depth+1)
		if errors.Is(err, errNoTextPart) {
			continue
		}
		if err != nil {
			return "", err
		}

		if isPreferredPart(part.Header.Get("Content-Type")) {
			return text, nil
		}
		if !foundFallback {
			fallback, foundFallback = text, true
		}
	}

	if foundFallback {
		return fallback, nil
	}
	return "", errNoTextPart
}

// isPreferredPart reports whether a part is plain text (the default without Content-Type)
// or a nested multipart, whose own preferred text part has already been selected.
func isPreferredPart(contentType string) bool {
	partType, _, _ := mime.ParseMediaType(contentType)
	return partType == "" || partType == "text/plain" || strings.HasPrefix(partType, "multipart/")
}

func transferDecoder(h header, body io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		return quotedprintable.NewReader(body)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, body)
	default:
		return body
	}
}
