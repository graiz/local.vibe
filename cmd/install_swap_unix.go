//go:build !windows

package cmd

import (
	"os"
	"syscall"
)

// swapIntoPlace renames the finished temp file over dest. A rename swaps the
// directory entry, so a running daemon keeps executing the old file.
func swapIntoPlace(tmp, dest string) error {
	if err := os.Rename(tmp, dest); err != nil {
		return installErr(dest, err)
	}
	return nil
}

// preserveOwner gives tmp the owner of the binary it replaces: the old
// in-place copy kept it, while a fresh temp file belongs to whoever runs the
// install — root under sudo, inside a user-owned Homebrew prefix.
// Best-effort; without root, chown to another user just fails.
func preserveOwner(tmp, dest string) {
	fi, err := os.Stat(dest)
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		_ = os.Chown(tmp, int(st.Uid), int(st.Gid))
	}
}
