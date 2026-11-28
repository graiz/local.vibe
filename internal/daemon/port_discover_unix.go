//go:build !windows

package daemon

import (
	"syscall"
)

// portFromProcessGroup returns the first listening TCP port owned by any
// process in the route's process group. Uses syscall.Getpgid + ps + lsof,
// all of which are unix-only.
func portFromProcessGroup(route *Route) (int, bool) {
	pid, ok := route.PIDValue()
	if !ok || !processAlive(pid) {
		return 0, false
	}
	pids := []int{pid}
	if pgid, err := syscall.Getpgid(pid); err == nil {
		if group, err := pidsInGroup(pgid); err == nil && len(group) > 0 {
			pids = group
		}
	}
	return listenPortOfPIDs(pids)
}
