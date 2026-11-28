//go:build linux

package daemon

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Linux process lookups, read straight from procfs instead of lsof/ps.
//
// lsof is not part of a minimal Debian/Fedora/Arch install, and every
// adoption, repair, kill_port and ownership check depends on these two
// questions — so on a box without it, managed routes silently lost their
// self-healing. procfs answers both without forking:
//
//   - /proc/net/tcp and tcp6 list every socket in this network namespace
//     with its state (0A = LISTEN), local port and inode;
//   - /proc/<pid>/fd/* are symlinks, and a socket's reads "socket:[<inode>]".
//
// Only processes this user can inspect show up — fds of another user's
// process are unreadable without root. That is the same boundary lsof has
// when run unprivileged (the daemon always is), so behavior matches macOS.

// tcpListenState is the kernel's TCP_LISTEN, as printed in the st column.
const tcpListenState = "0A"

// procRoot is the procfs mount; a variable so tests can point it at a fixture.
var procRoot = "/proc"

// listenInodes maps the inode of every LISTEN TCP socket (v4 and v6) to its
// local port.
func listenInodes() map[uint64]int {
	inodes := make(map[uint64]int)
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(procRoot, "net", name))
		if err != nil {
			continue
		}
		parseProcNetTCP(f, inodes)
		f.Close()
	}
	return inodes
}

// parseProcNetTCP adds the LISTEN entries of one /proc/net/tcp{,6} table to
// inodes. Columns: sl local_address rem_address st tx:rx tr:when retrnsmt
// uid timeout inode ...; local_address is HEXADDR:HEXPORT.
func parseProcNetTCP(r interface{ Read([]byte) (int, error) }, inodes map[uint64]int) {
	sc := bufio.NewScanner(r)
	sc.Scan() // header
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[3] != tcpListenState {
			continue
		}
		colon := strings.LastIndexByte(f[1], ':')
		if colon < 0 {
			continue
		}
		port, err := strconv.ParseUint(f[1][colon+1:], 16, 16)
		if err != nil || port == 0 {
			continue
		}
		inode, err := strconv.ParseUint(f[9], 10, 64)
		if err != nil || inode == 0 {
			continue
		}
		inodes[inode] = int(port)
	}
}

// socketInodes returns the socket inodes pid holds open, in fd order (the
// order lsof lists them in). Unreadable fd dirs (another user's process, or
// one that just exited) yield nothing.
func socketInodes(pid int) []uint64 {
	dir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	// ReadDir sorts names as strings ("10" < "3"); sort them as fds.
	fds := make([]int, 0, len(entries))
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			fds = append(fds, n)
		}
	}
	sort.Ints(fds)
	var out []uint64
	for _, fd := range fds {
		link, err := os.Readlink(filepath.Join(dir, strconv.Itoa(fd)))
		if err != nil || !strings.HasPrefix(link, "socket:[") || !strings.HasSuffix(link, "]") {
			continue
		}
		if n, err := strconv.ParseUint(link[len("socket:["):len(link)-1], 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// pidsListeningOnPort returns the PIDs (visible to this user) holding a
// LISTEN socket on the given TCP port. Empty when nobody listens.
func pidsListeningOnPort(port int) []int {
	want := make(map[uint64]bool)
	for inode, p := range listenInodes() {
		if p == port {
			want[inode] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		for _, inode := range socketInodes(pid) {
			if want[inode] {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// listenPortOfPIDs returns the first TCP port one of pids is listening on,
// scanning pids in the order given and each one's fds in order — the same
// "first listener lsof prints" rule the macOS path applies, so a dev command
// running two servers resolves the same way on both. Only sockets those
// pids actually hold count — never another process's listener (the bug
// lsof's missing -a once caused on macOS).
func listenPortOfPIDs(pids []int) (int, bool) {
	if len(pids) == 0 {
		return 0, false
	}
	listening := listenInodes()
	for _, pid := range pids {
		for _, inode := range socketInodes(pid) {
			if p, ok := listening[inode]; ok {
				return p, true
			}
		}
	}
	return 0, false
}

// pidsInGroup returns every PID whose process group is pgid, from field 5 of
// /proc/<pid>/stat — what `ps -A -o pid=,pgid=` reports elsewhere, without
// depending on procps (absent from minimal Debian/container installs, where
// adoption and squatter detection would otherwise always fail).
func pidsInGroup(pgid int) ([]int, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if g, ok := procPGID(pid); ok && g == pgid {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// procPGID reads a process's group id from /proc/<pid>/stat.
func procPGID(pid int) (int, bool) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	return parseStatPGID(string(data))
}

// parseStatPGID extracts field 5 (pgrp) from a /proc/<pid>/stat line:
// "pid (comm) state ppid pgrp ...". comm may itself contain spaces and
// parentheses, so fields are counted from the *last* ')'.
func parseStatPGID(stat string) (int, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(stat[i+1:]) // state ppid pgrp ...
	if len(f) < 3 {
		return 0, false
	}
	n, err := strconv.Atoi(f[2])
	return n, err == nil
}

// pidCommandDefault returns a short command name for a pid from
// /proc/<pid>/comm (the kernel's 15-char task name). "" when unreadable.
func pidCommandDefault(pid int) string {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
