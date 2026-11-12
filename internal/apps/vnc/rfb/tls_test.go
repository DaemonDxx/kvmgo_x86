package rfb

import (
	"crypto/tls"
	"testing"
)

func TestVeNCryptTLSAuthTypes(t *testing.T) {
	noneOnly := SecurityOptions{VeNCrypt: true, NoneAllowed: true, TLS: &TLSOptions{}}
	if got := noneOnly.vencryptAuthTypes(); !equalUint32(got, []uint32{
		VeNCryptNone, VeNCryptX509None, VeNCryptTLSNone,
	}) {
		t.Fatalf("None auth types = %v", got)
	}

	auth := SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return true, nil },
		VNCAuth:  func(_, _ []byte) (bool, error) { return true, nil },
		TLS:      &TLSOptions{},
	}
	if got := auth.vencryptAuthTypes(); !equalUint32(got, []uint32{
		VeNCryptPlain, VeNCryptX509Plain, VeNCryptTLSPlain,
		VeNCryptVNCAuth, VeNCryptX509VNCAuth, VeNCryptTLSVNCAuth,
	}) {
		t.Fatalf("auth types = %v", got)
	}
}

func TestVeNCryptTLSNotOfferedWithoutCertificate(t *testing.T) {
	opts := SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return true, nil },
	}
	for _, authType := range opts.vencryptAuthTypes() {
		if isVeNCryptTLS(authType) {
			t.Fatalf("TLS auth type %d offered without certificate", authType)
		}
	}
}

func TestParseCipherSuitesDefaults(t *testing.T) {
	for _, spec := range []string{"", "ALL", "DEFAULT", "HIGH", "ALL:@SECLEVEL=0", "HIGH:!aNULL"} {
		suites, unknown := ParseCipherSuites(spec)
		if suites != nil {
			t.Fatalf("ParseCipherSuites(%q) = %v, want Go defaults", spec, suites)
		}
		if spec == "HIGH:!aNULL" && len(unknown) == 0 {
			t.Fatalf("ParseCipherSuites(%q) did not report !aNULL", spec)
		}
	}
}

func TestParseCipherSuitesExplicit(t *testing.T) {
	suites, unknown := ParseCipherSuites(
		"ECDHE-RSA-AES256-GCM-SHA384:ECDHE-RSA-AES128-GCM-SHA256")
	want := []uint16{
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	}
	if len(unknown) != 0 {
		t.Fatalf("unknown = %v", unknown)
	}
	if !equalUint16(suites, want) {
		t.Fatalf("suites = %v, want %v", suites, want)
	}
}

func TestParseCipherSuitesUnknown(t *testing.T) {
	suites, unknown := ParseCipherSuites("NOT-A-CIPHER:ECDHE-RSA-AES128-GCM-SHA256")
	if len(unknown) != 1 || unknown[0] != "NOT-A-CIPHER" {
		t.Fatalf("unknown = %v", unknown)
	}
	if !equalUint16(suites, []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256}) {
		t.Fatalf("suites = %v", suites)
	}

	suites, unknown = ParseCipherSuites("NOT-A-CIPHER")
	if suites != nil {
		t.Fatalf("suites = %v, want defaults", suites)
	}
	if len(unknown) != 1 {
		t.Fatalf("unknown = %v", unknown)
	}
}

func TestParseCipherSuitesTLS13Ignored(t *testing.T) {
	suites, unknown := ParseCipherSuites("TLS_AES_128_GCM_SHA256")
	if suites != nil || len(unknown) != 0 {
		t.Fatalf("suites = %v, unknown = %v", suites, unknown)
	}
}

func equalUint32(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalUint16(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
