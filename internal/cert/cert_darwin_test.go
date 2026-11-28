//go:build darwin

package cert

import (
	"errors"
	"strings"
	"testing"
)

// fakeSecurity scripts /usr/bin/security for TrustCA and records every call.
type fakeSecurity struct {
	calls    []string
	trusted  bool     // verify-cert succeeds
	hashes   []string // SHA-1s find-certificate lists for "local.vibe CA"
	addOut   string   // add-trusted-cert output on failure
	addFails bool
}

func (f *fakeSecurity) run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch args[0] {
	case "verify-cert":
		if f.trusted {
			return []byte("...certificate verification successful."), nil
		}
		return []byte("Cert Verify Result: CSSMERR_TP_NOT_TRUSTED"), errors.New("exit status 1")
	case "find-certificate":
		var b strings.Builder
		for _, h := range f.hashes {
			b.WriteString("SHA-1 hash: " + h + "\n    \"labl\"<blob>=\"local.vibe CA\"\n")
		}
		return []byte(b.String()), nil
	case "add-trusted-cert":
		if f.addFails {
			return []byte(f.addOut), errors.New("exit status 1")
		}
		return nil, nil
	}
	return nil, nil
}

func withFake(t *testing.T, f *fakeSecurity) string {
	t.Helper()
	prev := runSecurity
	runSecurity = f.run
	t.Cleanup(func() { runSecurity = prev })
	dir := t.TempDir()
	if _, _, err := EnsureCA(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func callsWith(f *fakeSecurity, verb string) []string {
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, verb) {
			out = append(out, c)
		}
	}
	return out
}

// Re-running setup on a machine whose CA is already trusted changes nothing:
// it used to delete the trusted CA and re-add it, which needs an interactive
// approval — over SSH the re-add failed and left the machine untrusted.
func TestTrustCAAlreadyTrustedIsLeftAlone(t *testing.T) {
	f := &fakeSecurity{trusted: true}
	dir := withFake(t, f)
	thumb, _ := CAThumbprint(dir)
	f.hashes = []string{thumb}
	if err := TrustCA(dir); err != nil {
		t.Fatal(err)
	}
	if n := len(callsWith(f, "add-trusted-cert")) + len(callsWith(f, "delete-certificate")); n != 0 {
		t.Fatalf("touched the keychain for an already-trusted CA: %v", f.calls)
	}
}

// A new CA is added first; older local.vibe CAs are removed by fingerprint
// only after that succeeded — never by name, never before.
func TestTrustCAAddsBeforeRemovingOld(t *testing.T) {
	f := &fakeSecurity{hashes: []string{"OLDHASH"}}
	dir := withFake(t, f)
	if err := TrustCA(dir); err != nil {
		t.Fatal(err)
	}
	addAt, delAt := -1, -1
	for i, c := range f.calls {
		if strings.HasPrefix(c, "add-trusted-cert") && addAt < 0 {
			addAt = i
		}
		if strings.HasPrefix(c, "delete-certificate") {
			if !strings.Contains(c, "-Z OLDHASH") {
				t.Fatalf("deleted something other than the old CA by fingerprint: %q", c)
			}
			delAt = i
		}
	}
	if addAt < 0 || delAt < addAt {
		t.Fatalf("want add, then delete of OLDHASH: %v", f.calls)
	}
}

// No GUI session (SSH, a remote shell): trust can't be approved. Report it as
// ErrTrustNeedsInteraction and leave the keychain exactly as it was.
func TestTrustCANeedsInteractionLeavesKeychainAlone(t *testing.T) {
	f := &fakeSecurity{hashes: []string{"OLDHASH"}, addFails: true,
		addOut: "SecTrustSettingsSetTrustSettings: The authorization was denied since no user interaction was possible."}
	dir := withFake(t, f)
	err := TrustCA(dir)
	if !errors.Is(err, ErrTrustNeedsInteraction) {
		t.Fatalf("err = %v; want ErrTrustNeedsInteraction", err)
	}
	if d := callsWith(f, "delete-certificate"); len(d) != 0 {
		t.Fatalf("removed certificates although trust failed: %v", d)
	}
}

// Any other add failure is still a plain error.
func TestTrustCAOtherFailureIsAnError(t *testing.T) {
	f := &fakeSecurity{addFails: true, addOut: "SecCertificateCreateFromData: Unknown format"}
	dir := withFake(t, f)
	err := TrustCA(dir)
	if err == nil || errors.Is(err, ErrTrustNeedsInteraction) {
		t.Fatalf("err = %v; want a plain error", err)
	}
}

// Review of #33: this exact CA present but verify-cert failing (trust granted
// only in the user's own domain, which root's check can't see) must never be
// deleted before a successful add — over SSH the add is refused, and deleting
// first left the machine with no CA at all.
func TestTrustCAPresentButUnverifiedIsNeverDeletedFirst(t *testing.T) {
	for _, refused := range []bool{true, false} {
		f := &fakeSecurity{addFails: refused,
			addOut: "SecTrustSettingsSetTrustSettings: The authorization was denied since no user interaction was possible."}
		dir := withFake(t, f)
		thumb, _ := CAThumbprint(dir)
		f.hashes = []string{thumb}
		err := TrustCA(dir)
		if refused && !errors.Is(err, ErrTrustNeedsInteraction) {
			t.Fatalf("refused add: err = %v; want ErrTrustNeedsInteraction", err)
		}
		if !refused && err != nil {
			t.Fatalf("add ok: err = %v", err)
		}
		if d := callsWith(f, "delete-certificate"); len(d) != 0 {
			t.Fatalf("refused=%v: deleted this CA: %v", refused, d)
		}
	}
}
