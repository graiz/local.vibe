//go:build linux

package daemon

import (
	"net"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestParseProcNetTCPKeepsOnlyListeners(t *testing.T) {
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F3F 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 41001 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F3F 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 41002 1 0000000000000000 20 4 30 10 -1
   2: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 41003 1 0000000000000000 100 0 0 10 0
`
	got := map[uint64]int{}
	parseProcNetTCP(strings.NewReader(table), got)
	want := map[uint64]int{41001: 7999, 41003: 3000}
	if len(got) != len(want) || got[41001] != 7999 || got[41003] != 3000 {
		t.Fatalf("got %v, want %v (the ESTABLISHED row must be skipped)", got, want)
	}
}

func TestProcListenersFindOwnSocket(t *testing.T) {
	for _, network := range []string{"tcp4", "tcp6"} {
		addr := "127.0.0.1:0"
		if network == "tcp6" {
			addr = "[::1]:0"
		}
		ln, err := net.Listen(network, addr)
		if err != nil {
			t.Logf("%s unavailable: %v", network, err)
			continue
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if pids := pidsListeningOnPort(port); !slices.Contains(pids, os.Getpid()) {
			t.Errorf("%s: pidsListeningOnPort(%d) = %v, want our pid %d", network, port, pids, os.Getpid())
		}
		if _, ok := listenPortOfPIDs([]int{os.Getpid()}); !ok {
			t.Errorf("%s: listenPortOfPIDs(self) found no listener while listening on %d", network, port)
		}
		ln.Close()
		if pids := pidsListeningOnPort(port); slices.Contains(pids, os.Getpid()) {
			t.Errorf("%s: still reported as listening on %d after Close", network, port)
		}
	}
}

func TestParseStatPGIDHandlesTrickyComm(t *testing.T) {
	for stat, want := range map[string]int{
		"1234 (node) S 1 1234 1234 0 -1 4194560":          1234,
		"77 (my (weird) app) R 10 42 42 34816 77 4194304": 42,
		"5 (a b c) S 2 9 9":                               9,
	} {
		if got, ok := parseStatPGID(stat); !ok || got != want {
			t.Errorf("parseStatPGID(%q) = %d,%v, want %d", stat, got, ok, want)
		}
	}
	if _, ok := parseStatPGID("garbage"); ok {
		t.Error("garbage parsed")
	}
}

func TestProcGroupAndCommandForSelf(t *testing.T) {
	pgid, err := syscall.Getpgid(os.Getpid())
	if err != nil {
		t.Skip(err)
	}
	pids, err := pidsInGroup(pgid)
	if err != nil || !slices.Contains(pids, os.Getpid()) {
		t.Fatalf("pidsInGroup(%d) = %v, %v; want it to include our pid %d", pgid, pids, err, os.Getpid())
	}
	if pidCommandDefault(os.Getpid()) == "" {
		t.Error("pidCommandDefault(self) empty")
	}
}
