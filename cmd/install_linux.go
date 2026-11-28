//go:build linux

package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// installDestination on Linux is ~/.local/bin/vibe — user-owned, like the
// Homebrew prefix on macOS, so `vibe install` and `vibe dev` swap the binary
// without sudo. (/usr/local/bin is root-owned on Linux: `vibe dev`'s build
// into it failed with permission denied.) It's on PATH by default on
// Ubuntu/Debian (~/.profile adds it once it exists) and Fedora (~/.bashrc).
// No root unit ever executes this binary, so a user-writable path is safe.
func installDestination() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "/usr/local/bin/vibe"
	}
	return filepath.Join(home, ".local", "bin", "vibe")
}

// installPreflight refuses `sudo vibe install`: sudo points HOME at root's,
// so it would install into /root/.local/bin and leave the user's vibe (the
// one `vibe dev` and the systemd user unit run) stale — and the destination
// is user-owned, so sudo is never needed.
func installPreflight() error {
	if os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" {
		return errors.New("run `vibe install` without sudo — it installs to your ~/.local/bin, which you already own")
	}
	return nil
}

// sudoVibe is the command to suggest for a privileged vibe subcommand. sudo
// resets PATH to secure_path, which doesn't include ~/.local/bin, so a bare
// `sudo vibe setup` reports "command not found" for a default install; name
// the binary by its full path whenever it lives outside the system dirs.
func sudoVibe(sub string) string {
	self, err := os.Executable()
	if err != nil {
		return "sudo vibe " + sub
	}
	self, _ = filepath.EvalSymlinks(self)
	switch filepath.Dir(self) {
	case "/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin":
		return "sudo vibe " + sub
	}
	if strings.ContainsAny(self, " \t'\"") {
		self = "'" + strings.ReplaceAll(self, "'", `'\''`) + "'"
	}
	return "sudo " + self + " " + sub
}
