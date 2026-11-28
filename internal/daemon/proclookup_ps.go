//go:build !windows && !linux

package daemon

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
)

// lsof/ps-backed process lookups for macOS and the other BSD-ish unixes.
// Linux reads /proc instead (proclookup_linux.go): lsof and even procps are
// missing from minimal Debian/container installs, and procfs answers the
// same questions without forking.

// pidsListeningOnPort returns the PIDs with a LISTEN socket on the given TCP
// port, via `lsof -t -nP -iTCP:<port> -sTCP:LISTEN`. Empty on none (lsof exits
// non-zero when there are no matches — that's "nobody listening", not an error).
func pidsListeningOnPort(port int) []int {
	out, err := runTool("lsof", "-t", "-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN")
	if err != nil {
		return nil
	}
	var pids []int
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		if p, err := strconv.Atoi(strings.TrimSpace(scanner.Text())); err == nil {
			pids = append(pids, p)
		}
	}
	return pids
}

// listenPortOfPIDs invokes `lsof -a -iTCP -sTCP:LISTEN -P -n -p <csv>` for the
// given PIDs and returns the first listening TCP port owned by one of them.
//
// The `-a` is load-bearing: lsof ORs its selection filters by default, so
// `-iTCP -sTCP:LISTEN -p <pids>` without it means "(every TCP LISTEN socket on
// the machine) OR (all files of <pids>)" — i.e. it lists strangers' listeners
// too, and the parse below would return the first one. That is exactly how a
// managed route's repair adopted an unrelated app's recycled ephemeral port
// and started serving its 401s. `-a` ANDs the filters so only LISTEN sockets
// actually held by <pids> are returned.
func listenPortOfPIDs(pids []int) (int, bool) {
	if len(pids) == 0 {
		return 0, false
	}
	ids := make([]string, len(pids))
	for i, p := range pids {
		ids[i] = strconv.Itoa(p)
	}
	out, err := runTool("lsof", "-a", "-iTCP", "-sTCP:LISTEN", "-P", "-n", "-p", strings.Join(ids, ","))
	if err != nil {
		// lsof exits non-zero when there are no matching sockets — that's a
		// legitimate "no listener yet" case, not an error we should propagate.
		return 0, false
	}
	return parseLsofListenPort(string(out))
}

// pidsInGroup returns all process IDs whose process group matches pgid,
// via `ps -A -o pid=,pgid=`. Works on macOS and Linux.
func pidsInGroup(pgid int) ([]int, error) {
	out, err := runTool("ps", "-A", "-o", "pid=,pgid=")
	if err != nil {
		return nil, err
	}
	var pids []int
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		gid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		if gid == pgid {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// pidCommandDefault returns a short command name for a pid via
// `ps -p PID -o comm=`. Best-effort: returns "" on error or empty output.
func pidCommandDefault(pid int) string {
	out, err := runTool("ps", "-p", fmt.Sprintf("%d", pid), "-o", "comm=")
	if err != nil {
		return ""
	}
	cmd := strings.TrimSpace(string(out))
	// `ps -o comm=` returns the full path on macOS; trim to the basename for
	// readability in the recovery message.
	if i := strings.LastIndex(cmd, "/"); i >= 0 {
		cmd = cmd[i+1:]
	}
	return cmd
}
