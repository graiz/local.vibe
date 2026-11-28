//go:build linux

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/graiz/local.vibe/internal/config"
)

// The Linux autostart hook is the systemd user unit setup installs
// (~/.config/systemd/user/vibe.service). These run as the user, against the
// user's own service manager — no sudo involved.

func userUnitInstalled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	return fileExists(linuxUserUnitPath(home))
}

func userSystemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func tryPlatformDaemonStart() (bool, error) {
	if !userUnitInstalled() {
		return false, nil
	}
	return true, userSystemctl("start", linuxUserUnitName)
}

// tryPlatformDaemonStop stops through systemd so Restart=always doesn't
// bring the daemon straight back the way a bare SIGTERM would — then also
// stops a daemon running outside the unit (`vibe serve` in a terminal, an
// older fork), which `systemctl stop` can't see; without that, "daemon
// stopped" was printed while it kept answering. stopStrayDaemon only signals
// a pidfile PID that is verifiably the user's own `vibe serve`.
func tryPlatformDaemonStop() (bool, error) {
	if !userUnitInstalled() {
		return false, nil
	}
	err := userSystemctl("stop", linuxUserUnitName)
	stopStrayDaemon(filepath.Join(config.Dir(), "daemon.pid"), os.Getuid())
	return true, err
}
