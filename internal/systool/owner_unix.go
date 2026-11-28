//go:build !windows

package systool

import (
	"os"
	"syscall"
)

func rootOwnedNotShared(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && fi.Mode().Perm()&0o022 == 0
}
