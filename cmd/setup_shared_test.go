package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/graiz/local.vibe/internal/cert"
	"github.com/graiz/local.vibe/internal/config"
)

// Re-running setup must not reset a custom TLS port: the redirect step
// forwards 443 to the configured port, so a reset leaves 443 pointing at a
// port the daemon no longer listens on.
func TestTLSConfigForKeepsExistingPort(t *testing.T) {
	home := t.TempDir()
	got := tlsConfigFor(home, map[string]any{"enabled": false, "port": float64(8443), "certs_dir": "/custom"})
	if got["enabled"] != true {
		t.Errorf("enabled = %v; want true", got["enabled"])
	}
	if got["port"] != float64(8443) {
		t.Errorf("port = %v; want the existing 8443", got["port"])
	}
	if got["certs_dir"] != "/custom" {
		t.Errorf("certs_dir = %v; want the existing /custom", got["certs_dir"])
	}

	fresh := tlsConfigFor(home, nil)
	if fresh["port"] != config.DefaultTLSPort {
		t.Errorf("fresh port = %v; want default %d", fresh["port"], config.DefaultTLSPort)
	}
	if fresh["certs_dir"] != filepath.Join(home, ".vibe", "certs") {
		t.Errorf("fresh certs_dir = %v", fresh["certs_dir"])
	}
}

// A step that needs the user's attention (trusting the CA over SSH, where
// macOS can't ask for approval) is reported, not fatal: the remaining steps
// still run, and the closing note says how to finish.
func TestRunStepsWarningDoesNotStopSetup(t *testing.T) {
	ran := false
	steps := []setupStep{
		{"Trusting CA in macOS Keychain", func() error {
			return setupWarning{"run `sudo vibe setup` in Terminal on this Mac's screen to trust the CA"}
		}},
		{"Later step", func() error { ran = true; return nil }},
	}
	out := captureStdout(t, func() {
		warned, err := runSteps(steps)
		if err != nil || !warned {
			t.Fatalf("runSteps = %v, %v; want warned, nil", warned, err)
		}
	})
	if !ran {
		t.Fatal("a warning stopped the remaining steps")
	}
	for _, want := range []string{"needs attention", "Terminal on this Mac's screen"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "FAILED") {
		t.Errorf("a warning printed FAILED:\n%s", out)
	}
	if strings.Contains(setupDoneMessage(true), "complete") {
		t.Error("closing line claims setup is complete after a warning")
	}
}

// The trust step maps the CA's needs-interaction refusal to that warning.
func TestTrustStepNeedsInteractionIsWarning(t *testing.T) {
	err := trustStepResult(fmt.Errorf("%w (denied)", cert.ErrTrustNeedsInteraction))
	var w setupWarning
	if !errors.As(err, &w) || !strings.Contains(w.msg, "not over SSH") {
		t.Fatalf("got %v; want a setupWarning recommending an interactive run", err)
	}
	if plain := trustStepResult(errors.New("boom")); errors.As(plain, &w) || plain == nil {
		t.Fatalf("other failures must stay errors: %v", plain)
	}
	if trustStepResult(nil) != nil {
		t.Fatal("success must stay nil")
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = prev }()
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	fn()
	w.Close()
	return <-done
}
