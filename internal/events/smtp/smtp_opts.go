package smtp

import (
	"fmt"
	"path"
)

// WithImplicitTls makes the server expect TLS right away (usually port 465) instead of
// offering STARTTLS on a plaintext connection.
func WithImplicitTls() SmtpOpts {
	return func(s *SmtpServer) error {
		s.implicitTls = true
		return nil
	}
}

// WithAllowedClients restricts which client certificates may send notifications. Patterns
// use path.Match syntax, e.g. "*.prod.lan", and are matched against the certificate's
// common name and DNS SANs.
func WithAllowedClients(patterns []string) SmtpOpts {
	return func(s *SmtpServer) error {
		for _, pattern := range patterns {
			if _, err := path.Match(pattern, ""); err != nil {
				return fmt.Errorf("invalid allowed_clients pattern %q: %w", pattern, err)
			}
		}
		s.allowedClients = patterns
		return nil
	}
}
