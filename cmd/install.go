package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var installCmd = &cobra.Command{
	Use:   "install",
	Short: "Install the vibe binary to your PATH",
	Long:  `Copies the current binary to a standard location so it's available as 'vibe' in any terminal.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := installPreflight(); err != nil {
			return err
		}
		dest := installDestination()

		self, err := os.Executable()
		if err != nil {
			return fmt.Errorf("could not find current binary: %w", err)
		}
		// Resolve symlinks so we copy the real binary
		self, _ = filepath.EvalSymlinks(self)

		if self == dest {
			fmt.Printf("already installed at %s\n", dest)
			return nil
		}

		if err := installTo(self, dest); err != nil {
			return err
		}
		fmt.Printf("installed → %s\n", dest)
		return nil
	},
}

// installTo installs the binary at dest, signed the way `vibe dev` signs its
// builds (macOS only; a no-op elsewhere) so an installed vibe keeps its
// privacy grants across updates too. It copies to a temp file beside dest,
// signs that, and renames it into place — never rewriting dest in place: the
// daemon runs from that path, and modifying a running signed Mach-O gets it
// (and the next exec of that file) killed.
func installTo(self, dest string) error {
	// Replace a symlink's target, not the link (copying through it used to).
	if real, err := filepath.EvalSymlinks(dest); err == nil {
		dest = real
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create install dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(dest)+".tmp*")
	if err != nil {
		return fmt.Errorf("install to %s: %w\n(try running with elevated privileges)", dest, err)
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath) // no-op once renamed
	if err := copyFile(self, tmpPath); err != nil {
		return fmt.Errorf("install to %s: %w", dest, err)
	}
	if err := os.Chmod(tmpPath, 0755); err != nil {
		return fmt.Errorf("install to %s: %w", dest, err)
	}
	preserveOwner(tmpPath, dest) // under sudo, don't leave a root-owned binary
	signBuild(tmpPath)
	return swapIntoPlace(tmpPath, dest)
}

// codesignCmd signs a built binary in place — setup.sh runs it on the binary
// it just built, before copying it into place.
var codesignCmd = &cobra.Command{
	Use:    "codesign <path>",
	Short:  "Sign a built vibe binary with this machine's signing identity (macOS)",
	Hidden: true,
	Args:   cobra.ExactArgs(1),
	Run:    func(cmd *cobra.Command, args []string) { signBuild(args[0]) },
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	// A write error can surface only at close (full disk, network mount);
	// ignoring it would install a truncated binary over a working one.
	return out.Close()
}

func init() {
	rootCmd.AddCommand(installCmd)
	rootCmd.AddCommand(codesignCmd)
}

func installErr(dest string, err error) error {
	return fmt.Errorf("install to %s: %w\n(if the directory isn't writable, run with elevated privileges)", dest, err)
}
