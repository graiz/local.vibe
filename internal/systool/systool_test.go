//go:build !windows

package systool

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPathFindsRootOwnedSystemTool(t *testing.T) {
	p, err := Path("sh")
	if err != nil {
		t.Fatalf("Path(sh): %v", err)
	}
	if filepath.Base(p) != "sh" {
		t.Errorf("got %s", p)
	}
}

// A user-writable copy must never be returned, even when it is the only one.
func TestPathIgnoresUserOwnedCandidates(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("files created as root would be root-owned")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "vibe-systool-test")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	old := Dirs
	Dirs = []string{dir}
	defer func() { Dirs = old }()
	if p, err := Path("vibe-systool-test"); err == nil {
		t.Fatalf("returned user-owned %s", p)
	}
}
