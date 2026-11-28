//go:build windows

package systool

import "os"

// Windows uses winutil.Sys32 instead; nothing here is called there.
func rootOwnedNotShared(os.FileInfo) bool { return false }
