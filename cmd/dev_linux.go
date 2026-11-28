//go:build linux

package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/graiz/local.vibe/internal/config"
)

// restartDaemonForDev restarts the systemd user unit — deterministic, and
// KillMode=process keeps managed dev servers alive for re-adoption. A daemon
// running outside the unit (`vibe serve` in a terminal) is stopped first:
// otherwise the unit's copy can't bind, crash-loops, and `vibe dev` reports
// the old daemon's answer as a successful restart. Without the unit (setup
// not run) it just kills the daemon; `vibe dev` then reports it as not
// running, which is accurate.
func restartDaemonForDev() error {
	if userUnitInstalled() {
		if userSystemctl("is-active", "--quiet", linuxUserUnitName) != nil {
			stopStrayDaemon(filepath.Join(config.Dir(), "daemon.pid"), os.Getuid())
		}
		if err := userSystemctl("restart", linuxUserUnitName); err != nil {
			return err
		}
		if userSystemctl("is-active", "--quiet", linuxUserUnitName) != nil {
			return fmt.Errorf("%s is not active after restart — see `systemctl --user status %s` and ~/.vibe/daemon.log", linuxUserUnitName, linuxUserUnitName)
		}
		return nil
	}
	pid, err := readDaemonPID()
	if err != nil || pid <= 0 {
		return nil
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Signal(os.Kill)
	}
	return nil
}
