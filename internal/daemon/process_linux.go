//go:build linux

package daemon

import (
	"os"
	"os/exec"
	"syscall"
)

// buildShellCommand on Linux uses `$SHELL -lic`, like macOS. Under the
// systemd user unit the daemon starts with systemd's bare PATH, and the
// version managers dev servers depend on (nvm, fnm, pyenv, …) add themselves
// to ~/.bashrc — *below* the `case $- in *i*) ;; *) return;; esac` guard
// Debian/Ubuntu's stock .bashrc opens with. Verified in an Ubuntu 24.04 VM
// via systemd-run --user: `bash -c` and `bash -lc` both miss an nvm-style
// PATH entry; only `-lic` finds it. The cost is two harmless lines bash
// prints when interactive without a tty ("cannot set terminal process
// group", "no job control in this shell") at the top of each route's log.
// Kept as its own GOOS file rather than shared with darwin on purpose.
func buildShellCommand(routeCmd string) *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
	}
	return exec.Command(shell, "-lic", routeCmd)
}

// applySpawnAttrs puts each managed child in a new session (Setsid), which
// also makes it a new process group with pgid == pid — everything the group
// kills, adoption and ownership checks rely on, exactly as Setpgid did.
//
// Setsid rather than Setpgid because of `-lic`: an interactive bash in a
// background process group that can reach a controlling terminal sends
// itself SIGTTIN until it is foregrounded. Whenever the daemon has a tty —
// `vibe serve` in a terminal, `go test` in an ssh/Lima shell — every route
// froze in state T and never bound its port (reproduced in an Ubuntu VM
// under `script`). A new session has no controlling terminal, so bash just
// runs without job control. The systemd unit and the forked daemon (also
// Setsid) never had a tty, which is why this only showed up interactively.
func applySpawnAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func afterSpawn(name string, cmd *exec.Cmd) { _, _ = name, cmd }
func afterExit(name string)                 { _ = name }

func killProcessTree(name string, cmd *exec.Cmd) error {
	_ = name
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pgid, err := syscall.Getpgid(cmd.Process.Pid)
	if err == nil {
		return syscall.Kill(-pgid, syscall.SIGTERM)
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}

// killProcessTreeForce is the SIGKILL escalation for a group that ignored
// SIGTERM (Stop's grace period lapsed with part of the tree still alive). It
// signals -pid directly rather than looking the group up: the leader has
// often already exited (a shell that honored TERM while its node grandchild
// trapped it), and Getpgid on a dead leader fails. applySpawnAttrs makes every
// child its own group leader, so pgid == pid; and a pgid cannot be recycled
// while its group still has members, so -pid can only reach this tree.
func killProcessTreeForce(name string, cmd *exec.Cmd) error {
	_ = name
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 1 {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// killAdoptedProcessForce is killAdoptedProcess's SIGKILL escalation. Only
// valid right after killAdoptedProcess verified pid as a group leader (Stop's
// sequence): if the leader has since exited, Getpgid fails but its group may
// live on (a TERM-trapping grandchild), and that group's id cannot have been
// recycled while it has members — so -pid is still only this tree. A live pid
// that is NOT a group leader was never ours and is left alone.
func killAdoptedProcessForce(pid int) error {
	if pid <= 1 || pid == os.Getpid() {
		return nil
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid != pid {
		return nil
	}
	return syscall.Kill(-pid, syscall.SIGKILL)
}

// killAdoptedProcess terminates a managed child the daemon re-adopted after a
// restart — it has the process-group leader PID but no *exec.Cmd. It signals
// the whole process group, matching killProcessTree's semantics for children
// the daemon spawned itself.
// The PID comes from routes.json and may be stale: the daemon was down while
// the real child exited, and the OS may have recycled the number. Signalling a
// whole process group off a recycled PID would hit an unrelated tree, so the
// ownership of the PID is verified first. applySpawnAttrs starts every managed
// child with Setpgid, making it its own group leader (pgid == pid); a PID that
// isn't a group leader was therefore never one of ours, and is left alone
// rather than signalled individually. This mirrors the refusal guards in
// safeKillPID / killPort.
func killAdoptedProcess(pid int) error {
	if pid <= 1 || pid == os.Getpid() {
		return nil
	}
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		return nil // already gone
	}
	if pgid != pid {
		return nil // not a group leader — not a child we spawned
	}
	return syscall.Kill(-pgid, syscall.SIGTERM)
}

// treeAlive reports whether any member of the process group led by pid is
// still alive. Stop waits on this rather than the leader alone: the leader is
// usually a login shell or npm that exits promptly on SIGTERM while the
// grandchild actually holding the port (node) traps TERM and lives on.
// kill(-pgid, 0) succeeds while any member exists (EPERM also means one
// exists but isn't ours to signal); ESRCH means the group is empty.
func treeAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(-pid, 0)
	return err == nil || err == syscall.EPERM
}
