//go:build !windows

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// defaultVibeInstallPath is the fallback path when `which vibe` fails: the
// same per-OS location `vibe install` and setup.sh use (Homebrew prefix on
// macOS, ~/.local/bin on Linux).
func defaultVibeInstallPath() string {
	return installDestination()
}

// replaceVibeBinary builds the source tree and atomically swaps it into
// place. Build to a temp file first so a compile failure doesn't truncate
// the running binary, and so we can SIGKILL the running process *after*
// the new binary is on disk — LaunchAgent's KeepAlive then resurrects it
// pointing at the new code.
//
// A symlinked binary is replaced at its target, not the link: the autostart
// unit (systemd ExecStart, LaunchAgent) records the resolved path, so
// renaming the build over the link would leave the daemon restarting on the
// old target while `vibe dev` reports success.
func replaceVibeBinary(srcDir, binary string) error {
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	tmpBin := binary + ".tmp"
	build := exec.Command("go", "build", "-o", tmpBin, ".")
	build.Dir = srcDir
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		os.Remove(tmpBin)
		return fmt.Errorf("build failed: %w", err)
	}
	// Sign before the swap so the installed binary is never unsigned-new.
	signBuild(tmpBin)
	if err := os.Rename(tmpBin, binary); err != nil {
		os.Remove(tmpBin)
		return fmt.Errorf("install failed: %w", err)
	}
	return nil
}

// restartDaemonForDev is per-OS: dev_darwin.go (launchctl kickstart) and
// dev_unix_other.go (kill + manual restart).
