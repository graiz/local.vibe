//go:build darwin || linux

package cmd

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"

	"github.com/graiz/local.vibe/internal/vibeskill"
)

// The sudo-aware halves of setup shared by macOS and Linux. Both run
// `sudo vibe setup`, so everything written into the user's home (certs,
// config, the autostart unit, the agent skill) resolves through SUDO_USER
// and is written *as* that user (asUser) — never with root's credentials.

// installVibeSkillBestEffort runs the skill install as a labeled step but never
// fails setup — on error it prints a "skipped" note and returns. No-op when
// --no-skill was passed.
func installVibeSkillBestEffort() {
	if setupNoSkill {
		return
	}
	fmt.Printf("  %-54s", "Installing agent skill (~/.claude/skills/local-vibe)...")
	if err := installVibeSkill(); err != nil {
		fmt.Printf("skipped (%v)\n", err)
		return
	}
	fmt.Println("ok")
}

// installVibeSkill writes the global local.vibe agent skill into the real
// user's home (not root's, when invoked via sudo), as that user (asUser), so
// the tree is theirs to edit or remove.
func installVibeSkill() error {
	home, err := realUserHome()
	if err != nil {
		return err
	}
	return asUser(func() error {
		_, err := vibeskill.InstallTo(home)
		return err
	})
}

// sudoUser returns the account that invoked `sudo vibe setup`, when there is
// one other than root. Everything setup writes into the user's home — certs,
// config, the LaunchAgent, the agent skill — resolves through it and is
// written as it (asUser).
func sudoUser() (*user.User, bool) {
	name := os.Getenv("SUDO_USER")
	if name == "" || name == "root" {
		return nil, false
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, false
	}
	return u, true
}

// realUserHome is the invoking user's home: the sudo caller's under sudo,
// else the current user's.
func realUserHome() (string, error) {
	if u, ok := sudoUser(); ok {
		return u.HomeDir, nil
	}
	return os.UserHomeDir()
}

func openTTYPlatform() (*os.File, error) {
	return os.Open("/dev/tty")
}

func generateCerts() error {
	home, _ := realUserHome()
	// As the user (asUser): ~/.vibe and the certs end up owned by them — the
	// user-mode daemon must write daemon.pid, daemon.log and the socket there
	// (issues #2 and #5) — and a symlink planted under ~ can't redirect a
	// root write.
	return asUser(func() error {
		vibeDir := filepath.Join(home, ".vibe")
		if err := os.MkdirAll(vibeDir, 0755); err != nil {
			return fmt.Errorf("create %s: %w", vibeDir, err)
		}
		return generateCertsIn(home)
	})
}

func trustCA() error {
	home, _ := realUserHome()
	return trustCAIn(home)
}
