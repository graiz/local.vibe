//go:build windows

package cmd

import (
	"fmt"
	"os"
	"time"
)

// swapIntoPlace installs tmp at dest. Windows refuses to replace an .exe
// that is running (the daemon's image handle), but does allow renaming it:
// move the current binary aside to dest.old.<ts>, then move tmp in — the
// same trick `vibe dev` uses (replaceVibeBinary). The .old file is cleaned up
// on a later run once nothing executes it.
func swapIntoPlace(tmp, dest string) error {
	cleanStaleOldBinaries(dest)
	old := ""
	if _, err := os.Stat(dest); err == nil {
		old = dest + ".old." + fmt.Sprint(time.Now().UnixNano())
		if err := os.Rename(dest, old); err != nil {
			return installErr(dest, err)
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		if old != "" {
			if rerr := os.Rename(old, dest); rerr != nil {
				return fmt.Errorf("install to %s: %w — and restoring the previous binary failed too (%v); it is at %s", dest, err, rerr, old)
			}
		}
		return installErr(dest, err)
	}
	return nil
}

// preserveOwner: Windows ACLs are inherited from the directory.
func preserveOwner(string, string) {}
