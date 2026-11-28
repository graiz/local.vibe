//go:build darwin || linux

package cmd

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// repairRootOwnedDir hands home/<parents...>/<leaf> back to the sudo caller
// when an earlier setup left it root-owned (setups before asUser created
// some dirs under ~ with root's MkdirAll — on macOS ~/Library/LaunchAgents —
// and the user, and so asUser, can then neither replace nor unlink what's
// inside).
//
// This is the one place root still changes ownership under ~, so it trusts no
// path: it walks down from the home directory with O_NOFOLLOW at every step
// and chowns the open fd, never a name. Every intermediate component must be
// a real directory owned by the user — a symlink (~/Library -> /Library would
// aim this at /Library/LaunchAgents) or anyone else's dir stops the walk with
// nothing touched — and only a leaf owned by root is changed. Best-effort:
// any surprise means no repair, and the caller's next write reports it.
func repairRootOwnedDir(home string, path ...string) {
	u, ok := sudoUser()
	if !ok || len(path) == 0 {
		return
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return
	}
	fd, err := unix.Open(home, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return
	}
	for i, name := range path {
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
		unix.Close(fd)
		if err != nil {
			return
		}
		fd = next
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil {
			break
		}
		if i < len(path)-1 {
			if int(st.Uid) != uid {
				break
			}
			continue
		}
		if st.Uid == 0 {
			_ = unix.Fchown(fd, uid, gid)
		}
	}
	unix.Close(fd)
}
