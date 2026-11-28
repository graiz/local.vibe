//go:build linux

package cmd

import (
	"fmt"
	"github.com/graiz/local.vibe/internal/systool"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/graiz/local.vibe/internal/cert"
	"github.com/graiz/local.vibe/internal/vibeskill"
)

// uninstallPlatform reverses every artifact Linux setup installs (see
// linux_units.go). Each step is best-effort so a partial setup still
// converges to clean. Like macOS and Windows, the vibe binary is left alone.
func uninstallPlatform() error {
	if os.Getuid() != 0 {
		return fmt.Errorf("uninstall requires root — run: %s", sudoVibe("uninstall"))
	}
	// As with setup: the per-user half (the daemon's user unit, NSS entries,
	// ~/.vibe/certs, the skill) belongs to the sudo caller. From a bare root
	// shell it would silently "clean" /root and leave the real user's daemon
	// restarting at every login.
	if _, ok := sudoUser(); !ok {
		return fmt.Errorf("run uninstall via sudo from the account that ran setup (%s) — the per-user parts live in that account", sudoVibe("uninstall"))
	}
	fmt.Println("Removing local.vibe from Linux...")
	fmt.Println()
	systemctl, _ := systool.Path("systemctl")
	sys := func(args ...string) {
		if systemctl != "" {
			_ = exec.Command(systemctl, args...).Run()
		}
	}

	home, _ := realUserHome()

	// 1. The daemon's user unit. Stopping it stops the daemon (managed
	//    children survive, as on macOS — KillMode=process).
	if home != "" {
		if unit := linuxUserUnitPath(home); fileExists(unit) {
			_, _ = runAsUser("systemctl", "--user", "disable", "--now", linuxUserUnitName)
			_ = asUser(func() error { return os.Remove(unit) })
			_, _ = runAsUser("systemctl", "--user", "daemon-reload")
			fmt.Println("  Daemon user unit removed")
		}
	}

	// 2. Redirect. Stopping the unit runs ExecStop (delete table); the
	//    explicit delete covers a unit that was already gone.
	sys("disable", "--now", filepath.Base(linuxRedirectUnit))
	_ = os.Remove(linuxRedirectUnit)
	if nft, err := systool.Path("nft"); err == nil {
		_ = exec.Command(nft, "delete", "table", "inet", "vibe").Run()
	}
	_ = os.Remove(linuxNFTDropIn)
	_ = os.Remove(filepath.Dir(linuxNFTDropIn)) // only if empty
	_ = os.Remove(linuxRedirectRuleset)
	fmt.Println("  nftables redirect removed")

	// 3. DNS routing. ExecStop deletes vibe0, which drops resolved's
	//    per-link config with it.
	sys("disable", "--now", filepath.Base(linuxDNSUnit))
	_ = os.Remove(linuxDNSUnit)
	if ip, err := systool.Path("ip"); err == nil {
		_ = exec.Command(ip, "link", "delete", "dev", linuxDNSLink).Run()
	}
	if fileExists(linuxNMUnmanagedConf) {
		_ = os.Remove(linuxNMUnmanagedConf)
		sys("reload", "NetworkManager")
	}
	sys("daemon-reload")
	// Cached *.vibe answers would otherwise keep resolving to 127.0.0.1
	// for their TTL after the route to the resolver is gone.
	if rc, err := systool.Path("resolvectl"); err == nil {
		_ = exec.Command(rc, "flush-caches").Run()
	}
	fmt.Println("  *.vibe DNS routing removed")

	if home != "" {
		// 4. CA trust — read ca.pem before the certs dir goes (p11-kit
		//    removes by file).
		certsDir := filepath.Join(home, ".vibe", "certs")
		if err := cert.UntrustCA(certsDir); err != nil {
			fmt.Fprintf(os.Stderr, "  warning: removing CA from system store: %v\n", err)
		} else {
			fmt.Println("  Trusted CA removed from system store")
		}
		switch removed, haveCertutil := untrustCAInBrowsers(home); {
		case !haveCertutil:
			fmt.Println("  certutil not installed — skipped browser (NSS) databases; remove \"local.vibe CA\" from browser settings if it's there")
		case removed > 0:
			fmt.Printf("  Trusted CA removed from %d browser (NSS) database(s)\n", removed)
		default:
			fmt.Println("  No browser (NSS) database held the CA")
		}
		// Removals under ~ run as the user too: as root, a symlinked
		// ancestor (~/.claude -> /somewhere) would aim RemoveAll outside
		// the home dir.
		_ = asUser(func() error { return os.RemoveAll(certsDir) })
		fmt.Println("  ~/.vibe/certs removed")

		_ = asUser(func() error { return vibeskill.UninstallFrom(home) })
		fmt.Println("  ~/.claude/skills/local-vibe removed")
	}

	_ = os.Remove(linuxConfDir) // only if empty — after UntrustCA, which keeps a CA copy there

	fmt.Println()
	fmt.Println("Uninstall complete.")
	fmt.Println("(The `vibe` binary is still installed — delete it manually if you want a fully clean machine.)")
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
