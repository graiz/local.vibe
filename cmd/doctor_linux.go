//go:build linux

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// redirectMechanismName is the Linux privileged-port layer: an nft table.
func redirectMechanismName() string { return "nftables" }

// platformRepairRedirect re-applies the nft table by restarting the unit
// that owns it — the same ruleset file boot uses, so --fix and boot can't
// disagree. The usual cause is something replacing the whole ruleset
// (`nft flush ruleset`, a firewall reload the unit isn't tied to). Ports
// are baked into the ruleset at setup; after changing them in config.json,
// re-run `sudo vibe setup`.
func platformRepairRedirect() error {
	if !fileExists(linuxRedirectUnit) {
		return fmt.Errorf("%s is not installed — run `%s`", linuxRedirectUnit, sudoVibe("setup"))
	}
	c := exec.Command("sudo", "systemctl", "restart", filepath.Base(linuxRedirectUnit))
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}
