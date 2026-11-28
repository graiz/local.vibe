// Package systool resolves system tools for code running as root.
//
// `sudo vibe setup` must never take a tool's location from PATH: sudo keeps
// the caller's PATH wherever secure_path isn't configured (Arch's stock
// sudoers leaves it commented out; `sudo env PATH=$PATH …` is common because
// ~/.local/bin isn't in secure_path), so an `nft` or `ip` dropped into a
// user-writable directory would be run as root — and, since setup bakes the
// resolved path into persistent root units, keep running as root at every
// boot. This is the Linux counterpart of winutil.Sys32: a fixed list of
// system directories, and only a root-owned file nobody else can write.
package systool

import (
	"fmt"
	"os"
	"path/filepath"
)

// Dirs are the only places Path looks, in order.
var Dirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// Path returns the absolute path of a system tool, or an error when no
// trustworthy copy exists. A candidate qualifies only if, after resolving
// symlinks, it is a regular executable file owned by root and not writable
// by group or others, inside a directory with the same properties.
func Path(name string) (string, error) {
	for _, dir := range Dirs {
		p := filepath.Join(dir, name)
		if trusted(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found in %v (or not root-owned)", name, Dirs)
}

func trusted(p string) bool {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	fi, err := os.Stat(real)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return false
	}
	if !rootOwnedNotShared(fi) {
		return false
	}
	di, err := os.Stat(filepath.Dir(real))
	return err == nil && rootOwnedNotShared(di)
}
