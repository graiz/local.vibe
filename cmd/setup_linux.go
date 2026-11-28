//go:build linux

package cmd

import (
	"encoding/json"
	"fmt"
	"github.com/graiz/local.vibe/internal/systool"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/graiz/local.vibe/internal/netprobe"
)

// Linux setup. Request path:
//
//	browser → systemd-resolved (~vibe routed via the vibe0 dummy link)
//	        → daemon's embedded resolver on 127.0.0.1:5354 (A=127.0.0.1)
//	        → nft `table inet vibe` (loopback 80/443 → daemon HTTP/TLS ports)
//	        → daemon (systemd user unit) → app
//
// Root installs two oneshot system units that run only ip/resolvectl/nft
// against root-owned files; the daemon itself runs as the user. Every
// artifact is listed in linux_units.go and reversed by uninstall_linux.go.
// Design notes and the VM experiments behind them:
// docs/superpowers/specs/2026-11-28-linux-support-design.md.

func setupPlatform() error {
	if os.Getuid() != 0 {
		return fmt.Errorf("setup requires root — run: %s", sudoVibe("setup"))
	}
	if _, ok := sudoUser(); !ok {
		return fmt.Errorf("run setup via sudo from your own account (%s) — the daemon runs as that user, not root", sudoVibe("setup"))
	}
	tools, err := linuxPreflight()
	if err != nil {
		return err
	}

	home, _ := realUserHome()
	warnIfNotUserInstall(home)
	httpPort, tlsPort := configuredDaemonPortsIn(home)
	dnsListen := linuxDNSListenIn(home)

	fmt.Println("Setting up local.vibe on Linux...")
	fmt.Println()
	steps := []setupStep{
		{"Generating TLS certificates (*.vibe)", generateCerts},
		{"Trusting CA in system store", trustCA},
		{"Enabling TLS + DNS resolver in daemon config", func() error { return enableLinuxDaemonConfig(home, dnsListen) }},
		{fmt.Sprintf("Routing *.vibe DNS to %s (%s)", dnsListen, linuxDNSLink), func() error { return installDNSUnit(tools, dnsListen) }},
		{fmt.Sprintf("Installing nftables redirect (80→%d, 443→%d)", httpPort, tlsPort), func() error { return installRedirectUnit(tools, httpPort, tlsPort) }},
		{"Installing daemon user unit (start at login)", installUserUnit},
		{"Starting the daemon", func() error { return startLinuxDaemon(home, httpPort) }},
		{"Verifying DNS resolution (test.vibe → 127.0.0.1)", verifyLinuxDNS},
		{"Verifying the :80/:443 redirect", func() error { return verifyLinuxRedirect(httpPort, tlsPort) }},
		// Last, and a warning rather than a failure (trustCAInBrowsersStep):
		// browser trust can fail for reasons unrelated to vibe (dpkg lock
		// held by unattended-upgrades, one locked Firefox profile), and that
		// must not leave DNS, the redirect and the daemon uninstalled. The
		// system store is already trusted by now.
		{"Trusting CA in browser (NSS) databases", trustCAInBrowsersStep},
	}
	warned, err := runSteps(steps)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nSetup failed: %v\n", err)
		return err
	}
	installVibeSkillBestEffort()

	fmt.Println()
	fmt.Println(setupDoneMessage(warned))
	fmt.Println("The daemon runs as a systemd user service and starts at login.")
	fmt.Println("Restart any open browser so it picks up the new certificate authority.")
	if promptYN("Open https://local.vibe in your browser now?") {
		startAsUser("xdg-open", "https://local.vibe")
	}
	return nil
}

// warnIfNotUserInstall flags a setup run from a binary other than the user's
// ~/.local/bin/vibe — typically a stale /usr/local/bin/vibe from an older
// install, which sudo's secure_path finds first for a bare `sudo vibe
// setup`. The user unit records whichever binary ran setup, while `vibe dev`
// updates ~/.local/bin/vibe, so they'd silently diverge.
func warnIfNotUserInstall(home string) {
	self, err := os.Executable()
	if err != nil {
		return
	}
	self, _ = filepath.EvalSymlinks(self)
	want := filepath.Join(home, ".local", "bin", "vibe")
	wantReal, err := filepath.EvalSymlinks(want)
	if err != nil || wantReal == self {
		return
	}
	fmt.Printf("⚠ setup is running %s, but your install is %s.\n", self, want)
	fmt.Printf("  The daemon will run the binary setup ran, while `vibe dev` updates %s.\n", want)
	fmt.Printf("  Remove the other copy and re-run: sudo %s setup\n\n", want)
}

// linuxTools are the absolute paths of the system tools setup bakes into the
// root units. Resolved once via systool — fixed system dirs, root-owned
// files only, never PATH (sudo may keep the user's).
type linuxTools struct {
	ip, resolvectl, nft, systemctl string
}

// linuxPreflight checks everything setup depends on before changing
// anything, so an unsupported box gets one clear message instead of a
// half-installed state to unwind.
func linuxPreflight() (linuxTools, error) {
	var t linuxTools
	var missing []string
	look := func(dst *string, name, pkg string) {
		p, err := systool.Path(name)
		if err != nil {
			missing = append(missing, fmt.Sprintf("%s (package: %s)", name, pkg))
			return
		}
		*dst = p
	}
	look(&t.systemctl, "systemctl", "systemd")
	if t.systemctl == "" {
		return t, fmt.Errorf("systemd not detected — Linux setup currently requires a systemd-based distro")
	}
	out, _ := exec.Command(t.systemctl, "--version").Output()
	if v := parseSystemdVersion(string(out)); v != 0 && v < linuxMinSystemd {
		return t, fmt.Errorf("systemd %d is too old — vibe needs systemd >= %d (Ubuntu 22.04+, Debian 12+, current Fedora/Arch)", v, linuxMinSystemd)
	}
	look(&t.resolvectl, "resolvectl", "systemd-resolved")
	look(&t.ip, "ip", "iproute2")
	look(&t.nft, "nft", "nftables")
	if len(missing) > 0 {
		return t, fmt.Errorf("missing required tools: %s", strings.Join(missing, ", "))
	}
	if exec.Command(t.systemctl, "is-active", "--quiet", "systemd-resolved").Run() != nil {
		return t, fmt.Errorf(`systemd-resolved is not running. vibe routes *.vibe through it. Enable it with:
  sudo systemctl enable --now systemd-resolved
  sudo ln -sf /run/systemd/resolve/stub-resolv.conf /etc/resolv.conf
then re-run: %s`, sudoVibe("setup"))
	}
	if data, err := os.ReadFile("/etc/resolv.conf"); err != nil || !resolvConfUsesStub(string(data)) {
		return t, fmt.Errorf(`/etc/resolv.conf does not point at systemd-resolved's stub (127.0.0.53), so lookups bypass the
per-domain routing vibe installs. Point it there with:
  sudo ln -sf /run/systemd/resolve/stub-resolv.conf /etc/resolv.conf
then re-run: %s`, sudoVibe("setup"))
	}
	return t, nil
}

// linuxDNSListenIn is the resolver address for this user: an existing
// 127.x non-:53 listen setting is kept (the user moved it on purpose),
// anything else becomes linuxDNSListen — :53 is systemd-resolved's.
func linuxDNSListenIn(home string) string {
	cfg := readConfigMap(home)
	if daemon, ok := cfg["daemon"].(map[string]any); ok {
		if dns, ok := daemon["dns"].(map[string]any); ok {
			if l, ok := dns["listen"].(string); ok {
				if canon, ok := canonicalLinuxDNSListen(l); ok {
					return canon
				}
			}
		}
	}
	return linuxDNSListen
}

// canonicalLinuxDNSListen validates a configured listen address and returns
// it rebuilt from its parsed parts — never the raw string. The value comes
// from the user-writable config.json and is baked into a root-owned systemd
// unit (vibe-dns.service), so the raw text must never reach it: a newline in
// the port ("127.0.0.1:53\nExecStart=/tmp/x") would inject unit lines that
// run as root at every boot. Only an IPv4 loopback host works at all: vibe0
// has just an IPv4 address, and resolved won't use an IPv6 server on a link
// without IPv6. Port 53 is systemd-resolved's own.
func canonicalLinuxDNSListen(l string) (string, bool) {
	host, portStr, err := net.SplitHostPort(l)
	if err != nil {
		return "", false
	}
	ip := net.ParseIP(host).To4()
	if ip == nil || ip[0] != 127 {
		return "", false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 || port == 53 || strconv.Itoa(port) != portStr {
		return "", false
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), true
}

func enableLinuxDaemonConfig(home, dnsListen string) error {
	cfgPath := filepath.Join(home, ".vibe", "config.json")
	return asUser(func() error {
		return updateConfigJSON(cfgPath, func(daemon map[string]any) {
			daemon["tls"] = tlsConfigFor(home, daemon["tls"])
			dns, _ := daemon["dns"].(map[string]any)
			if dns == nil {
				dns = map[string]any{}
			}
			dns["enabled"] = true
			dns["listen"] = dnsListen
			daemon["dns"] = dns
		})
	})
}

// writeIfChanged writes content to path (creating parent dirs) and reports
// whether anything changed, so re-running setup doesn't needlessly bounce
// units.
func writeIfChanged(path, content string, perm os.FileMode) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, []byte(content), perm)
}

// enableSystemUnit reloads systemd and (re)starts a oneshot unit so its
// current ExecStart lines run now — `enable --now` alone is a no-op on an
// already-active unit and would leave stale rules/links in place.
func enableSystemUnit(t linuxTools, unit string) error {
	for _, args := range [][]string{
		{"daemon-reload"},
		{"reenable", unit}, // reenable refreshes [Install] symlinks a previous version left
		{"restart", unit},
	} {
		if out, err := exec.Command(t.systemctl, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %w — %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func installDNSUnit(t linuxTools, listen string) error {
	if _, err := os.Stat(filepath.Dir(linuxNMUnmanagedConf)); err == nil {
		changed, err := writeIfChanged(linuxNMUnmanagedConf, renderNMUnmanagedConf(), 0644)
		if err != nil {
			return err
		}
		if changed {
			// Reload, not restart: a restart would bounce the user's network.
			_ = exec.Command(t.systemctl, "reload", "NetworkManager").Run()
		}
	}
	if _, err := writeIfChanged(linuxDNSUnit, renderDNSUnit(t.ip, t.resolvectl, listen), 0644); err != nil {
		return err
	}
	if err := enableSystemUnit(t, filepath.Base(linuxDNSUnit)); err != nil {
		return err
	}
	// Drop any NXDOMAIN cached for a .vibe name looked up before routing
	// existed, or the first visit after setup fails until the TTL lapses.
	_ = exec.Command(t.resolvectl, "flush-caches").Run()
	return nil
}

func installRedirectUnit(t linuxTools, httpPort, tlsPort int) error {
	if _, err := writeIfChanged(linuxRedirectRuleset, renderRedirectRuleset(httpPort, tlsPort), 0644); err != nil {
		return err
	}
	if _, err := writeIfChanged(linuxRedirectUnit, renderRedirectUnit(t.nft, httpPort, tlsPort), 0644); err != nil {
		return err
	}
	if _, err := writeIfChanged(linuxNFTDropIn, renderNFTDropIn(t.nft), 0644); err != nil {
		return err
	}
	return enableSystemUnit(t, filepath.Base(linuxRedirectUnit))
}

// linuxUserUnitPath is the daemon's unit file under home.
func linuxUserUnitPath(home string) string {
	return filepath.Join(home, ".config", "systemd", "user", linuxUserUnitName)
}

func installUserUnit() error {
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("could not locate vibe binary: %w", err)
	}
	binary, _ = filepath.EvalSymlinks(binary)
	home, _ := realUserHome()
	unitPath := linuxUserUnitPath(home)
	unit := renderUserUnit(binary, filepath.Join(home, ".vibe", "daemon.log"))
	// As the user (asUser): the unit and any dirs created for it are theirs
	// (the user manager can't read a root-owned unit dir), and a symlink
	// planted anywhere along ~/.config/systemd/user can't turn this into a
	// root write — or a root chown — of a system file.
	return asUser(func() error {
		_, err := writeIfChanged(unitPath, unit, 0644)
		return err
	})
}

// startLinuxDaemon (re)starts the user unit so a re-run picks up the current
// binary and config, then waits for the HTTP listener. A daemon started by
// hand earlier (`vibe daemon start` → fork, `vibe serve`) is stopped first,
// or the unit's copy would fail to bind — but only after isVibeDaemonPID
// confirms the pidfile names the user's own vibe daemon (we are root here).
func startLinuxDaemon(home string, httpPort int) error {
	if u, ok := sudoUser(); ok && !userUnitActive() {
		uid, _ := strconv.Atoi(u.Uid)
		stopStrayDaemon(filepath.Join(home, ".vibe", "daemon.pid"), uid)
	}
	for _, args := range [][]string{
		{"--user", "daemon-reload"},
		{"--user", "enable", linuxUserUnitName},
		{"--user", "restart", linuxUserUnitName},
	} {
		if out, err := runAsUser("systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w — %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if netprobe.DaemonAnswers("http", httpPort, 300*time.Millisecond) {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return daemonStartFailed(filepath.Join(home, ".vibe", "daemon.log"))
}

func userUnitActive() bool {
	_, err := runAsUser("systemctl", "--user", "is-active", "--quiet", linuxUserUnitName)
	return err == nil
}

func verifyLinuxDNS() error {
	var lastErr error
	for i := 0; i < 10; i++ {
		addrs, err := net.LookupHost("test.vibe")
		if err == nil {
			for _, a := range addrs {
				if a == "127.0.0.1" {
					return nil
				}
			}
			return fmt.Errorf("test.vibe resolved to %v, expected 127.0.0.1", addrs)
		}
		lastErr = err
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("test.vibe did not resolve: %w\n`resolvectl status %s` should list the ~vibe domain and the daemon's resolver", lastErr, linuxDNSLink)
}

func verifyLinuxRedirect(httpPort, tlsPort int) error {
	if !netprobe.DaemonAnswers("http", 80, 2*time.Second) {
		return fmt.Errorf("http://127.0.0.1:80 doesn't reach the daemon on :%d — check `sudo nft list table inet vibe`", httpPort)
	}
	if !netprobe.DaemonAnswers("https", 443, 2*time.Second) {
		return fmt.Errorf("https://127.0.0.1:443 doesn't reach the daemon on :%d — check `sudo nft list table inet vibe`", tlsPort)
	}
	return nil
}

// userCmd builds a command that runs as the sudo caller inside their
// session, with the environment `systemctl --user` and desktop tools need to
// find the user's service manager and bus (sudo scrubs both). Not under
// sudo, it's the plain command.
func userCmd(name string, args ...string) *exec.Cmd {
	u, ok := sudoUser()
	if !ok {
		return exec.Command(name, args...)
	}
	runtimeDir := "/run/user/" + u.Uid
	sudo, err := systool.Path("sudo")
	if err != nil {
		sudo = "/usr/bin/sudo"
	}
	return exec.Command(sudo, append([]string{
		"-u", u.Username, "--",
		"env",
		"HOME=" + u.HomeDir,
		"XDG_RUNTIME_DIR=" + runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(runtimeDir, "bus"),
		name,
	}, args...)...)
}

// runAsUser runs userCmd to completion and returns its combined output.
func runAsUser(name string, args ...string) ([]byte, error) {
	return userCmd(name, args...).CombinedOutput()
}

// startAsUser launches userCmd and returns without waiting. For xdg-open
// this matters: the browser it starts inherits any stdout/stderr pipe, so a
// CombinedOutput-style wait blocks setup until the browser exits.
func startAsUser(name string, args ...string) {
	c := userCmd(name, args...)
	if err := c.Start(); err == nil {
		go func() { _ = c.Wait() }() // reap; setup may exit first, which is fine
	}
}

// readConfigMap returns home/.vibe/config.json as a generic map (empty when
// missing or unparseable).
func readConfigMap(home string) map[string]any {
	m := map[string]any{}
	data, err := os.ReadFile(filepath.Join(home, ".vibe", "config.json"))
	if err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}
