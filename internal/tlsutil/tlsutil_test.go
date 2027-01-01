package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeKeyPair(t *testing.T, certFile, keyFile, cn string, mtime time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	keyDer, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDer}), 0o600))
	require.NoError(t, os.Chtimes(certFile, mtime, mtime))
	require.NoError(t, os.Chtimes(keyFile, mtime, mtime))
}

func commonName(t *testing.T, r *KeyPairReloader) string {
	t.Helper()
	cert, err := r.GetCertificate(nil)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	require.NoError(t, err)
	return leaf.Subject.CommonName
}

func TestKeyPairReloader(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	now := time.Now()

	writeKeyPair(t, certFile, keyFile, "first", now.Add(-time.Minute))
	r, err := NewKeyPairReloader(certFile, keyFile)
	require.NoError(t, err)
	assert.Equal(t, "first", commonName(t, r))

	// rotated certificate is picked up
	writeKeyPair(t, certFile, keyFile, "second", now)
	assert.Equal(t, "second", commonName(t, r))

	// a broken rotation keeps serving the last valid pair
	require.NoError(t, os.WriteFile(keyFile, []byte("garbage"), 0o600))
	assert.Equal(t, "second", commonName(t, r))
}

func TestNewKeyPairReloader_Invalid(t *testing.T) {
	_, err := NewKeyPairReloader("", "")
	assert.Error(t, err)

	_, err = NewKeyPairReloader("/does/not/exist", "/does/not/exist")
	assert.Error(t, err)
}

func TestCertPoolFromFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, os.WriteFile(file, []byte("not a cert"), 0o600))
	_, err := CertPoolFromFile(file)
	assert.Error(t, err)
}
