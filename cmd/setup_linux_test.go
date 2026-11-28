//go:build linux

package cmd

import (
	"os"
	"path/filepath"
	"testing"
)

// Only a 127.x IPv4 address can be baked into `resolvectl dns vibe0 …`:
// vibe0 carries just an IPv4 address, so resolved ignores an IPv6 server on
// it, and :53 belongs to systemd-resolved itself.
func TestLinuxDNSListenInKeepsOnlyLoopbackV4(t *testing.T) {
	for listen, want := range map[string]string{
		"":                 linuxDNSListen,
		"127.0.0.1:53":     linuxDNSListen,
		"127.0.0.1:5399":   "127.0.0.1:5399",
		"127.0.0.2:5354":   "127.0.0.2:5354",
		"[::1]:5354":       linuxDNSListen,
		"0.0.0.0:5354":     linuxDNSListen,
		"192.168.1.5:5354": linuxDNSListen,
		"garbage":          linuxDNSListen,
		// The value lands in a root-owned unit: nothing but a clean
		// ip:port may survive.
		"127.0.0.1:53\nExecStart=/tmp/evil": linuxDNSListen,
		"127.0.0.1:5354\nExecStart=/x":      linuxDNSListen,
		"127.0.0.1:%h":                      linuxDNSListen,
		"127.0.0.1:5354 ; x":                linuxDNSListen,
		"127.0.0.1:+5354":                   linuxDNSListen,
		"127.0.0.1:05354":                   linuxDNSListen,
		"127.0.0.1:70000":                   linuxDNSListen,
	} {
		home := t.TempDir()
		if listen != "" {
			if err := os.MkdirAll(filepath.Join(home, ".vibe"), 0755); err != nil {
				t.Fatal(err)
			}
			cfg := `{"daemon":{"dns":{"listen":"` + listen + `"}}}`
			if err := os.WriteFile(filepath.Join(home, ".vibe", "config.json"), []byte(cfg), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if got := linuxDNSListenIn(home); got != want {
			t.Errorf("listen %q: got %q, want %q", listen, got, want)
		}
	}
}
