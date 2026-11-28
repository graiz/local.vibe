//go:build linux

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// isVibeDaemonPID reports whether pid is a `vibe serve` process owned by uid.
// ~/.vibe/daemon.pid is user-writable and goes stale (a crash or SIGKILL
// leaves it behind and the kernel reuses PIDs), so a live PID from it says
// nothing about what that process is. Setup runs as root, where a bare
// liveness check followed by SIGTERM could hit any system service; every
// pidfile-driven signal goes through this check first.
func isVibeDaemonPID(pid, uid int) bool {
	if pid <= 1 {
		return false
	}
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	var st syscall.Stat_t
	if err := syscall.Stat(dir, &st); err != nil || int(st.Uid) != uid {
		return false
	}
	// After `vibe dev` swaps the binary, the old daemon's exe reads
	// "…/vibe (deleted)" — still ours.
	exe, err := os.Readlink(filepath.Join(dir, "exe"))
	if err != nil || !strings.HasPrefix(filepath.Base(strings.TrimSuffix(exe, " (deleted)")), "vibe") {
		return false
	}
	cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil {
		return false
	}
	args := bytes.Split(bytes.TrimRight(cmdline, "\x00"), []byte{0})
	return len(args) >= 2 && string(args[1]) == "serve"
}

// stopStrayDaemon SIGTERMs a vibe daemon running outside the user unit (a
// `vibe serve` in a terminal, or a fork from before setup) and waits up to
// 3s for it to exit — otherwise the unit's copy can't bind and crash-loops
// while the old daemon keeps answering. Returns whether one was found.
func stopStrayDaemon(pidFile string, uid int) bool {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if !isVibeDaemonPID(pid, uid) {
		return false
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			break
		}
	}
	return true
}
