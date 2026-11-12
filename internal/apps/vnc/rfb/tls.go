package rfb

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"
)

// TLSOptions configures VeNCrypt X509/TLS security types. A nil TLSOptions
// disables all TLS-based types: anonymous TLS is intentionally not supported.
type TLSOptions struct {
	Certificate  tls.Certificate
	CipherSuites []uint16
	Timeout      time.Duration
}

func (o *TLSOptions) config() *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{o.Certificate},
		MinVersion:   tls.VersionTLS12,
		CipherSuites: o.CipherSuites,
	}
}

func startTLS(ctx context.Context, conn net.Conn, opts *TLSOptions) (net.Conn, error) {
	if opts == nil {
		return nil, fmt.Errorf("TLS is not configured")
	}
	if opts.Timeout > 0 {
		if err := conn.SetDeadline(time.Now().Add(opts.Timeout)); err != nil {
			return nil, fmt.Errorf("can't set TLS handshake deadline: %w", err)
		}
	}
	tlsConn := tls.Server(conn, opts.config())
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("can't start TLS: %w", err)
	}
	if opts.Timeout > 0 {
		_ = conn.SetDeadline(time.Time{})
	}
	return tlsConn, nil
}

var opensslCipherSuites = map[string]uint16{
	"ECDHE-RSA-AES128-GCM-SHA256":   tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	"ECDHE-RSA-AES256-GCM-SHA384":   tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	"ECDHE-ECDSA-AES128-GCM-SHA256": tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	"ECDHE-ECDSA-AES256-GCM-SHA384": tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	"ECDHE-RSA-CHACHA20-POLY1305":   tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	"ECDHE-ECDSA-CHACHA20-POLY1305": tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	"ECDHE-RSA-AES128-SHA":          tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
	"ECDHE-RSA-AES256-SHA":          tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
	"ECDHE-ECDSA-AES128-SHA":        tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
	"ECDHE-ECDSA-AES256-SHA":        tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
	"ECDHE-RSA-AES128-SHA256":       tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256,
	"ECDHE-ECDSA-AES128-SHA256":     tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256,
	"AES128-GCM-SHA256":             tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
	"AES256-GCM-SHA384":             tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	"AES128-SHA":                    tls.TLS_RSA_WITH_AES_128_CBC_SHA,
	"AES256-SHA":                    tls.TLS_RSA_WITH_AES_256_CBC_SHA,
}

var tls13CipherNames = map[string]struct{}{
	"TLS_AES_128_GCM_SHA256":       {},
	"TLS_AES_256_GCM_SHA384":       {},
	"TLS_CHACHA20_POLY1305_SHA256": {},
}

var opensslDefaultGroups = map[string]struct{}{
	"ALL":                 {},
	"DEFAULT":             {},
	"HIGH":                {},
	"MEDIUM":              {},
	"LOW":                 {},
	"COMPLEMENTOFDEFAULT": {},
	"COMPLEMENTOFALL":     {},
}

// ParseCipherSuites converts an OpenSSL-style cipher list from
// vnc.server.tls.ciphers into Go cipher suite IDs. ALL/DEFAULT/HIGH and other
// OpenSSL groups select Go defaults (nil). Unknown tokens are returned so the
// caller can log them; they do not break the rest of the list.
func ParseCipherSuites(spec string) ([]uint16, []string) {
	tokens := strings.FieldsFunc(spec, func(r rune) bool {
		return r == ':' || r == ',' || unicode.IsSpace(r)
	})
	if len(tokens) == 0 {
		return nil, nil
	}
	var (
		suites      []uint16
		unknown     []string
		useDefaults bool
		seen        = map[uint16]bool{}
	)
	for _, raw := range tokens {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}
		if strings.HasPrefix(token, "@") {
			// OpenSSL options such as @SECLEVEL=0 have no Go equivalent.
			continue
		}
		base := strings.ToUpper(strings.TrimLeft(token, "!+-"))
		if _, ok := opensslDefaultGroups[base]; ok {
			useDefaults = true
			continue
		}
		if _, ok := tls13CipherNames[base]; ok {
			// TLS 1.3 suites are not configurable in Go.
			continue
		}
		if suite, ok := opensslCipherSuites[base]; ok {
			if !seen[suite] {
				suites = append(suites, suite)
				seen[suite] = true
			}
			continue
		}
		unknown = append(unknown, token)
	}
	if useDefaults || len(suites) == 0 {
		return nil, unknown
	}
	return suites, unknown
}
