package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// setupNoSkill, when set via --no-skill, skips installing the global
// local.vibe agent skill (~/.claude/skills/local-vibe/SKILL.md).
var setupNoSkill bool

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Configure DNS and autostart (one-time, requires elevation)",
	Long: `Sets up DNS so *.vibe resolves to 127.0.0.1, installs port forwarding
rules (80 → 7999, 443 → 7443), and registers an autostart hook so the daemon
runs at login.

Setup also installs a global agent skill so coding agents (Claude Code, Codex,
etc.) discover local.vibe and register dev servers via vibe instead of guessing
ports. Skip it with --no-skill.

This command is idempotent — safe to run multiple times. Platform-specific
implementations live in setup_<goos>.go.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return setupPlatform()
	},
}

func init() {
	setupCmd.Flags().BoolVar(&setupNoSkill, "no-skill", false,
		"skip installing the global local.vibe agent skill")
}

type setupStep struct {
	name string
	fn   func() error
}

// setupWarning is a step outcome that needs the user's attention but must
// not stop setup — e.g. trusting the CA over SSH, where macOS can't ask for
// approval. msg says how to finish.
type setupWarning struct{ msg string }

func (w setupWarning) Error() string { return w.msg }

// runSteps runs steps in order; warned reports whether any needed attention.
func runSteps(steps []setupStep) (warned bool, err error) {
	var warnings []string
	for _, step := range steps {
		fmt.Printf("  %-54s", step.name+"...")
		if err := step.fn(); err != nil {
			var w setupWarning
			if errors.As(err, &w) {
				fmt.Println("needs attention")
				warnings = append(warnings, step.name+": "+w.msg)
				continue
			}
			fmt.Println("FAILED")
			return len(warnings) > 0, fmt.Errorf("%s: %w", step.name, err)
		}
		fmt.Println("ok")
	}
	if len(warnings) > 0 {
		fmt.Println("\nSetup finished, but needs attention:")
		for _, w := range warnings {
			fmt.Println("  • " + w)
		}
	}
	return len(warnings) > 0, nil
}

// setupDoneMessage is the closing line: "complete" only when nothing needs
// attention — after a skipped CA trust, HTTPS isn't working yet.
func setupDoneMessage(warned bool) string {
	if warned {
		return "Setup finished — see above for what still needs attention."
	}
	return "Setup complete! HTTPS enabled for all *.vibe domains."
}

// promptYN reads a y/n answer from /dev/tty when available (so it works under
// sudo, which may redirect stdin away from the terminal). On platforms
// without /dev/tty, falls back to stdin and defaults to yes when not
// interactive (CI, pipes).
func promptYN(question string) bool {
	tty, err := openTTYPlatform()
	if err != nil {
		fmt.Printf("\n%s — defaulting to yes\n", question)
		return true
	}
	defer tty.Close()

	fmt.Printf("\n%s [Y/n] ", question)
	scanner := bufio.NewScanner(tty)
	if !scanner.Scan() {
		return true
	}
	answer := strings.TrimSpace(strings.ToLower(scanner.Text()))
	return answer == "" || answer == "y" || answer == "yes"
}
