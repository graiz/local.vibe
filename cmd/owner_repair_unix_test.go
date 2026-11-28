//go:build darwin || linux

package cmd

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func statUID(fi os.FileInfo) int {
	if fi == nil {
		return -1
	}
	return int(fi.Sys().(*syscall.Stat_t).Uid)
}

// Runs only as root under sudo (e.g. `sudo -E go test -run RepairRootOwnedDir ./cmd`
// in a VM): it exercises real chown semantics.
func TestRepairRootOwnedDirOnlyTouchesRealRootOwnedLeaf(t *testing.T) {
	name := os.Getenv("SUDO_USER")
	if os.Geteuid() != 0 || name == "" || name == "root" {
		t.Skip("needs root via sudo")
	}
	u, err := user.Lookup(name)
	if err != nil {
		t.Skip(err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	home := t.TempDir()
	os.Chown(home, uid, gid)
	lib := filepath.Join(home, "Library")
	os.Mkdir(lib, 0755)
	os.Chown(lib, uid, gid)
	agents := filepath.Join(lib, "LaunchAgents")
	os.Mkdir(agents, 0755) // root-owned, as an old setup left it

	repairRootOwnedDir(home, "Library", "LaunchAgents")
	if st, _ := os.Stat(agents); statUID(st) != uid {
		t.Fatalf("root-owned LaunchAgents not handed back: uid %d", statUID(st))
	}

	// ~/Library -> a root-owned dir elsewhere: must not follow it.
	home2 := t.TempDir()
	os.Chown(home2, uid, gid)
	target := t.TempDir() // root-owned
	os.Mkdir(filepath.Join(target, "LaunchAgents"), 0755)
	os.Symlink(target, filepath.Join(home2, "Library"))
	repairRootOwnedDir(home2, "Library", "LaunchAgents")
	if st, _ := os.Stat(filepath.Join(target, "LaunchAgents")); statUID(st) != 0 {
		t.Fatal("followed a symlinked ~/Library and chowned a dir outside the home")
	}

	// Intermediate dir owned by someone else (root): stop.
	home3 := t.TempDir()
	os.Chown(home3, uid, gid)
	os.Mkdir(filepath.Join(home3, "Library"), 0755) // root-owned
	os.Mkdir(filepath.Join(home3, "Library", "LaunchAgents"), 0755)
	repairRootOwnedDir(home3, "Library", "LaunchAgents")
	if st, _ := os.Stat(filepath.Join(home3, "Library", "LaunchAgents")); statUID(st) != 0 {
		t.Fatal("descended through a dir the user doesn't own")
	}
}
