//go:build linux

package cert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TrustCA runs as root and reads ca.pem from the user's home; only a parsed
// CA certificate may ever be copied into the world-readable anchor, never the
// raw bytes of whatever the path points at.
func TestCAAnchorPEMRefusesNonCertificates(t *testing.T) {
	dir := t.TempDir()
	bogus := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(bogus, []byte("root:$6$secret-hash:19000:0:99999:7:::\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := caAnchorPEM(bogus); err == nil {
		t.Fatal("caAnchorPEM accepted a non-certificate file")
	}

	caCert, caKey, err := EnsureCA(dir + "/real")
	if err != nil || caCert == nil || caKey == nil {
		t.Fatal(err)
	}
	got, err := caAnchorPEM(filepath.Join(dir, "real", "ca.pem"))
	if err != nil {
		t.Fatalf("real CA refused: %v", err)
	}
	if !strings.HasPrefix(string(got), "-----BEGIN CERTIFICATE-----") || strings.Contains(string(got), "PRIVATE KEY") {
		t.Fatalf("anchor is not exactly one certificate block:\n%s", got)
	}
}
