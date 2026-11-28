//go:build !linux

package cmd

// installPreflight has nothing to check outside Linux: the macOS and Windows
// install destinations don't depend on whose HOME sudo leaves in place.
func installPreflight() error { return nil }
