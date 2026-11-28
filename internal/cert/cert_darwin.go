//go:build darwin

package cert

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// securityTool is addressed absolutely: TrustCA runs as root during setup,
// where a PATH lookup would be a privilege-escalation surface.
const securityTool = "/usr/bin/security"

const systemKeychain = "/Library/Keychains/System.keychain"

// runSecurity runs /usr/bin/security; swapped in tests.
var runSecurity = func(args ...string) ([]byte, error) {
	return exec.Command(securityTool, args...).CombinedOutput()
}

var sha1Line = regexp.MustCompile(`(?m)^SHA-1 hash: ([0-9A-Fa-f]{40}|\S+)`)

// TrustCA trusts the local CA in the macOS System Keychain. Requires root.
//
// Re-running it must never leave a working machine worse off:
//   - this exact CA already trusted ⇒ nothing is touched. Changing trust
//     settings needs an interactive approval, which an SSH session can't give;
//     the old delete-then-re-add left such a machine with no trusted CA.
//   - otherwise the CA is added first, and older "local.vibe CA" certificates
//     are removed by SHA-1 only after that succeeded — never by name, which
//     would also match the one just added.
//   - when macOS refuses because no one can approve it, the error wraps
//     ErrTrustNeedsInteraction and the keychain is left as it was.
func TrustCA(certsDir string) error {
	certPath := filepath.Join(certsDir, "ca.pem")
	thumb, err := CAThumbprint(certsDir)
	if err != nil {
		return fmt.Errorf("trust CA: %w", err)
	}
	present := map[string]bool{}
	if out, err := runSecurity("find-certificate", "-a", "-c", "local.vibe CA", "-Z", systemKeychain); err == nil {
		for _, m := range sha1Line.FindAllStringSubmatch(string(out), -1) {
			present[strings.ToUpper(m[1])] = true
		}
	}
	if present[thumb] {
		if _, err := runSecurity("verify-cert", "-c", certPath); err == nil {
			return nil // already trusted: leave it alone
		}
		// In the keychain but the check says untrusted. Never delete it
		// first: the check runs as root and can't see trust granted in the
		// user's own domain, and over SSH the add below is refused — a
		// delete here left the machine with no CA at all. add-trusted-cert
		// sets trust on a certificate that's already present.
	}

	if out, err := runSecurity("add-trusted-cert", "-d", "-r", "trustRoot", "-k", systemKeychain, certPath); err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "no user interaction was possible") || strings.Contains(msg, "authorization was denied") {
			return fmt.Errorf("%w (%s)", ErrTrustNeedsInteraction, msg)
		}
		return fmt.Errorf("trust CA: %w — %s", err, msg)
	}
	for h := range present {
		if h != thumb {
			_, _ = runSecurity("delete-certificate", "-Z", h, systemKeychain)
		}
	}
	return nil
}
