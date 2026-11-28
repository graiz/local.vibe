//go:build linux

package cmd

import (
	"fmt"
	"github.com/graiz/local.vibe/internal/systool"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Browser trust on Linux. Chrome/Chromium and Firefox ignore the system
// trust store and read NSS databases: Chrome a shared per-user one
// (~/.pki/nssdb), Firefox one per profile. Updating only the system store —
// what `update-ca-certificates` does — leaves every browser showing a
// certificate warning, which is the most common first-run failure for local
// CAs on Linux. certutil runs as the user so the databases stay theirs.

// nssDatabases lists the NSS databases under home worth installing into:
// Chrome's shared db (always — Chrome creates it on first run, and creating
// it ahead of time is harmless) plus every existing Firefox profile,
// in both the legacy (~/.mozilla) and XDG (~/.config/mozilla) locations,
// including the snap (Ubuntu's default Firefox) and flatpak layouts.
func nssDatabases(home string) []string {
	dbs := []string{filepath.Join(home, ".pki", "nssdb")}
	if st, err := os.Stat(filepath.Join(home, "snap", "chromium")); err == nil && st.IsDir() {
		dbs = append(dbs, filepath.Join(home, "snap", "chromium", "current", ".pki", "nssdb"))
	}
	// Flatpak Chromium-family browsers keep NSS under their sandbox HOME.
	for _, app := range []string{"org.chromium.Chromium", "com.google.Chrome", "com.brave.Browser", "com.microsoft.Edge"} {
		if st, err := os.Stat(filepath.Join(home, ".var", "app", app)); err == nil && st.IsDir() {
			dbs = append(dbs, filepath.Join(home, ".var", "app", app, ".pki", "nssdb"))
		}
	}
	for _, root := range []string{
		filepath.Join(home, ".mozilla", "firefox"),
		// Newer Firefox follows XDG for profiles it creates. setup runs under
		// sudo, which scrubs XDG_CONFIG_HOME, so this is the spec default.
		filepath.Join(home, ".config", "mozilla", "firefox"),
		filepath.Join(home, "snap", "firefox", "common", ".mozilla", "firefox"),
		filepath.Join(home, ".var", "app", "org.mozilla.firefox", ".mozilla", "firefox"),
	} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "cert9.db"))
		for _, m := range matches {
			dbs = append(dbs, filepath.Dir(m))
		}
	}
	return dbs
}

// findCertutil returns NSS's certutil, installing the distro's package for
// it when missing — setup is meant to be self-sufficient on a fresh box, and
// without certutil every browser rejects the certificate.
func findCertutil() (string, error) {
	if p, err := systool.Path("certutil"); err == nil {
		return p, nil
	}
	installers := []struct {
		bin  string
		args []string
	}{
		{"apt-get", []string{"install", "-y", "-q", "libnss3-tools"}},
		{"dnf", []string{"install", "-y", "-q", "nss-tools"}},
		{"pacman", []string{"-S", "--noconfirm", "--needed", "nss"}},
		{"zypper", []string{"--non-interactive", "install", "mozilla-nss-tools"}},
	}
	for _, in := range installers {
		pm, err := systool.Path(in.bin)
		if err != nil {
			continue
		}
		out, err := exec.Command(pm, in.args...).CombinedOutput()
		if err != nil && in.bin == "apt-get" {
			// Fresh images often ship with empty package lists ("Unable to
			// locate package"); refresh once and retry.
			if exec.Command(pm, "update", "-q").Run() == nil {
				out, err = exec.Command(pm, in.args...).CombinedOutput()
			}
		}
		if err != nil {
			return "", fmt.Errorf("certutil missing and `%s %s` failed: %v — %s", in.bin, strings.Join(in.args, " "), err, lastLine(out))
		}
		if p, err := systool.Path("certutil"); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("certutil (NSS tools) not found — install it (libnss3-tools / nss-tools / nss) and re-run setup, or browsers will reject *.vibe certificates")
}

// trustCAInBrowsersStep is the setup step: a failure becomes a setupWarning
// ("needs attention", listed at the end of setup) instead of aborting it.
func trustCAInBrowsersStep() error {
	if err := trustCAInBrowsers(); err != nil {
		return setupWarning{fmt.Sprintf("%v — browsers will warn on https://*.vibe until this succeeds; fix it and re-run: %s", err, sudoVibe("setup"))}
	}
	return nil
}

func trustCAInBrowsers() error {
	certutil, err := findCertutil()
	if err != nil {
		return err
	}
	home, _ := realUserHome()
	caPath := filepath.Join(home, ".vibe", "certs", "ca.pem")
	var failed []string
	for _, db := range nssDatabases(home) {
		if err := trustCAInNSSDB(certutil, db, caPath); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", db, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%s", strings.Join(failed, "; "))
	}
	return nil
}

func trustCAInNSSDB(certutil, db, caPath string) error {
	if _, err := os.Stat(filepath.Join(db, "cert9.db")); err != nil {
		if _, err := runAsUser("mkdir", "-p", db); err != nil {
			return err
		}
		if out, err := runAsUser(certutil, "-d", "sql:"+db, "-N", "--empty-password"); err != nil {
			return fmt.Errorf("create db: %v — %s", err, lastLine(out))
		}
	}
	// Replace rather than add: a stale CA (setup re-run after the certs dir
	// was wiped) under the same nickname would otherwise shadow the new one.
	_, _ = runAsUser(certutil, "-d", "sql:"+db, "-D", "-n", linuxCAName)
	if out, err := runAsUser(certutil, "-d", "sql:"+db, "-A", "-t", "C,,", "-n", linuxCAName, "-i", caPath); err != nil {
		return fmt.Errorf("%v — %s", err, lastLine(out))
	}
	return nil
}

// untrustCAInBrowsers removes vibe's CA from every NSS database setup could
// have written and returns how many entries it actually deleted. Best-effort:
// a missing certutil or db means nothing to undo. The NSS databases
// themselves (and an auto-installed certutil) are left in place on purpose —
// Chrome owns ~/.pki/nssdb and other tools may rely on certutil.
func untrustCAInBrowsers(home string) (removed int, haveCertutil bool) {
	certutil, err := systool.Path("certutil")
	if err != nil {
		return 0, false
	}
	for _, db := range nssDatabases(home) {
		if _, err := os.Stat(filepath.Join(db, "cert9.db")); err == nil {
			if _, err := runAsUser(certutil, "-d", "sql:"+db, "-D", "-n", linuxCAName); err == nil {
				removed++
			}
		}
	}
	return removed, true
}

func lastLine(out []byte) string {
	s := strings.TrimSpace(string(out))
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
