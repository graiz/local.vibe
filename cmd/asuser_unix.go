//go:build darwin || linux

package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
)

// asUser runs fn with the effective uid and primary gid of the sudo caller,
// then restores root. Every write `sudo vibe setup` makes inside the user's
// home goes through it.
//
// Why: the home directory is the user's, so anything running as the user can
// pre-plant symlinks there (~/.config/systemd/user/vibe.service ->
// /etc/sudoers.d/x, ~/.config -> /etc). As root, os.WriteFile / MkdirAll /
// Chown all follow them — writing root-chosen content through the link and
// then chowning the target to the user hands over root. With the user's
// credentials the kernel applies the user's own permissions, so a link into
// a system path just fails with EACCES, and everything created is owned by
// the user to begin with: no chown, no path-walking checks, no TOCTOU.
//
// fn must not exec anything: children would inherit a mixed root/user
// identity. Only file I/O belongs in here.
//
// Credentials are process-wide on darwin and, since Go 1.16, applied to all
// threads on Linux, and setup is single-threaded at this point — nothing
// else runs while they're dropped. Not under sudo, fn just runs.
func asUser(fn func() error) error {
	u, ok := sudoUser()
	if !ok || os.Geteuid() != 0 {
		return fn()
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("unusable uid/gid for %s", u.Username)
	}
	// Only the primary group: writing inside the user's own home needs
	// nothing more, and macOS setgroups rejects lists over 16 entries —
	// admin accounts are routinely in more than that.
	groups := []int{gid}
	savedGroups, err := syscall.Getgroups()
	if err != nil {
		return fmt.Errorf("getgroups: %w", err)
	}

	// Drop: groups and gid first — once euid is the user's, changing them
	// is no longer permitted.
	if err := syscall.Setgroups(groups); err != nil {
		return fmt.Errorf("setgroups: %w", err)
	}
	if err := syscall.Setegid(gid); err != nil {
		restoreRoot(savedGroups)
		return fmt.Errorf("setegid: %w", err)
	}
	if err := syscall.Seteuid(uid); err != nil {
		restoreRoot(savedGroups)
		return fmt.Errorf("seteuid: %w", err)
	}
	defer restoreRoot(savedGroups)
	err = fn()
	if errors.Is(err, os.ErrPermission) {
		err = fmt.Errorf("%w\n(vibe writes into your home as you, not as root; a root-owned or symlinked path there blocks it — check ownership under ~/.vibe and ~/.config)", err)
	}
	return err
}

// restoreRoot undoes asUser's drop. The real uid stayed 0, so this cannot
// fail on a sane system; if it somehow does, continuing would run the rest
// of setup with the wrong identity, so stop.
func restoreRoot(groups []int) {
	if err := syscall.Seteuid(0); err != nil {
		panic(fmt.Sprintf("vibe: could not restore root euid: %v", err))
	}
	if err := syscall.Setegid(0); err != nil {
		panic(fmt.Sprintf("vibe: could not restore root egid: %v", err))
	}
	if err := syscall.Setgroups(groups); err != nil {
		panic(fmt.Sprintf("vibe: could not restore root groups: %v", err))
	}
}
