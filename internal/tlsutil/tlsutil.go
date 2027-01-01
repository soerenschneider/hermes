// Package tlsutil contains TLS helpers shared by event sources.
package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// CertPoolFromFile reads PEM encoded CA certificates from caFile.
func CertPoolFromFile(caFile string) (*x509.CertPool, error) {
	data, err := os.ReadFile(caFile) // #nosec G304 -- path is part of the trusted configuration
	if err != nil {
		return nil, err
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("could not read valid cert data from %q", caFile)
	}
	return pool, nil
}

// KeyPairReloader serves a certificate / key pair from disk and reloads it when
// either file changes, so short-lived certificates can be rotated without restart.
type KeyPairReloader struct {
	certFile string
	keyFile  string

	mu      sync.Mutex
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
}

// NewKeyPairReloader loads the key pair once to fail fast on invalid files.
func NewKeyPairReloader(certFile, keyFile string) (*KeyPairReloader, error) {
	if len(certFile) == 0 || len(keyFile) == 0 {
		return nil, errors.New("certificate and key file must be set")
	}

	r := &KeyPairReloader{certFile: certFile, keyFile: keyFile}
	if _, err := r.get(); err != nil {
		return nil, err
	}
	return r, nil
}

// GetCertificate can be used as tls.Config.GetCertificate.
func (r *KeyPairReloader) GetCertificate(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
	return r.get()
}

func (r *KeyPairReloader) get() (*tls.Certificate, error) {
	certStat, err := os.Stat(r.certFile)
	if err != nil {
		return nil, err
	}
	keyStat, err := os.Stat(r.keyFile)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cert != nil && certStat.ModTime().Equal(r.certMod) && keyStat.ModTime().Equal(r.keyMod) {
		return r.cert, nil
	}

	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		if r.cert != nil {
			// files may be in the middle of being rotated, keep serving the old pair
			return r.cert, nil
		}
		return nil, err
	}

	r.cert = &cert
	r.certMod = certStat.ModTime()
	r.keyMod = keyStat.ModTime()
	return r.cert, nil
}
