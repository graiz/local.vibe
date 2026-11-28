package cmd

import (
	"fmt"
	"strings"
)

// The files `sudo vibe setup` writes on Linux, rendered as pure functions so
// their exact content is unit-tested on every platform (the setup code that
// writes them only builds on linux). Each is reversed by uninstall_linux.go.

const (
	// linuxConfDir holds root-owned config vibe's system units read. Not
	// /etc/nftables.d: some distros' nftables.conf include that directory,
	// which would load our table a second time outside our unit's control.
	linuxConfDir = "/etc/vibe"

	linuxRedirectRuleset = linuxConfDir + "/redirect.nft"
	linuxRedirectUnit    = "/etc/systemd/system/vibe-redirect.service"
	// linuxNFTDropIn hooks nftables.service so every start/restart/reload
	// of it re-loads vibe's table (see renderNFTDropIn).
	linuxNFTDropIn = "/etc/systemd/system/nftables.service.d/90-vibe.conf"
	linuxDNSUnit   = "/etc/systemd/system/vibe-dns.service"
	// linuxNMUnmanagedConf tells NetworkManager to leave vibe0 alone, so it
	// never "takes over" the externally created link and pushes empty DNS
	// settings for it to systemd-resolved over ours.
	linuxNMUnmanagedConf = "/etc/NetworkManager/conf.d/90-vibe.conf"

	// linuxUserUnitName is the per-user daemon unit under
	// ~/.config/systemd/user.
	linuxUserUnitName = "vibe.service"

	// linuxDNSLink is the dummy interface .vibe DNS is routed through.
	// systemd-resolved routes by link, refuses to configure DNS on `lo`, and a
	// global-scope server would receive *every* lookup (it is a default route)
	// — so vibe gets a link of its own whose only job is the ~vibe domain.
	linuxDNSLink = "vibe0"
	// linuxDNSLinkAddr gives vibe0 an IPv4 address: resolved activates a
	// link's DNS scope only when the link has an address in that family.
	// RFC 5737 TEST-NET-1, /32 — no route is installed for it.
	linuxDNSLinkAddr = "192.0.2.1/32"
	// linuxDNSListen is where the daemon's embedded resolver listens on
	// Linux: an unprivileged port, since the daemon runs as the user and
	// systemd-resolved owns 127.0.0.53:53. Port-suffixed DNS servers need
	// systemd >= 246 (linuxMinSystemd).
	linuxDNSListen  = "127.0.0.1:5354"
	linuxMinSystemd = 246

	// linuxCAName is the nickname / file stem the local CA is installed under
	// in the system trust store and NSS databases.
	linuxCAName = "local.vibe CA"
)

// renderRedirectRuleset is vibe's nft table: loopback :80/:443 → the daemon's
// HTTP/TLS ports. The leading `table` + `delete table` pair makes `nft -f`
// an atomic replace whether or not the table already exists (nft -f is one
// transaction), so re-applying with new ports never leaves a gap or a dup.
//
// Numeric priority -100 rather than `dstnat`: the keyword form on an output
// hook needs nftables >= 1.0.9, which Ubuntu 22.04 and Debian 12 predate.
func renderRedirectRuleset(httpPort, tlsPort int) string {
	return fmt.Sprintf(`#!/usr/sbin/nft -f
# Managed by vibe — do not edit. Removed by `+"`vibe uninstall`"+`.
# Redirects loopback :80/:443 to the vibe daemon (HTTP %[1]d, HTTPS %[2]d).
table inet vibe
delete table inet vibe
table inet vibe {
	chain output {
		type nat hook output priority -100; policy accept;
		ip daddr 127.0.0.1 tcp dport 80 redirect to :%[1]d
		ip daddr 127.0.0.1 tcp dport 443 redirect to :%[2]d
	}
}
`, httpPort, tlsPort)
}

// renderRedirectUnit loads the ruleset at boot. Ordered after
// nftables.service so a boot-time `flush ruleset` from /etc/nftables.conf
// runs first; later flushes are handled by renderNFTDropIn.
//
// The unit runs nft against a root-owned file, never the vibe binary: the
// binary usually lives somewhere user-writable, and a root unit exec'ing it
// would hand root to anything running as the user.
func renderRedirectUnit(nftPath string, httpPort, tlsPort int) string {
	return fmt.Sprintf(`# Managed by vibe — do not edit. Removed by `+"`vibe uninstall`"+`.
[Unit]
Description=local.vibe loopback redirect (80→%[3]d, 443→%[4]d)
After=nftables.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%[1]s -f %[2]s
ExecStop=-%[1]s delete table inet vibe

[Install]
WantedBy=multi-user.target
`, nftPath, linuxRedirectRuleset, httpPort, tlsPort)
}

// renderNFTDropIn re-loads vibe's table after nftables.service loads its
// config. Debian/Ubuntu's /etc/nftables.conf starts with `flush ruleset`,
// and nftables.service runs it on start *and* reload (ExecReload=), so
// either wipes our table. Unit dependencies can't cover this: PartOf=
// propagates only stop/restart, and nothing propagates a start of a unit
// we're already active beside — verified in a VM, `systemctl start
// nftables` and `reload nftables` both dropped the table. Hooking the unit
// itself catches all three. ExecReload= lines in a drop-in append to the
// unit's own, so ours runs after its flush. firewalld needs no hook: it
// only replaces its own tables (verified on Fedora — the table survived
// firewall-cmd --reload and a firewalld restart). A drop-in for a unit that
// isn't installed is inert.
func renderNFTDropIn(nftPath string) string {
	return fmt.Sprintf(`# Managed by vibe — do not edit. Removed by `+"`vibe uninstall`"+`.
# Re-load vibe's redirect table after nftables.service (re)loads
# /etc/nftables.conf, which flushes the whole ruleset.
[Service]
ExecStartPost=-%[1]s -f %[2]s
ExecReload=-%[1]s -f %[2]s
`, nftPath, linuxRedirectRuleset)
}

// renderDNSUnit creates vibe0 and routes ~vibe through it to the daemon's
// resolver. default-route=false keeps every other lookup off this link, so
// DNS keeps working when the daemon is down (.vibe just fails fast).
// PartOf systemd-resolved re-applies the link config if resolved is
// restarted (it does persist it today, but that's an implementation detail).
//
// The link must opt out of resolved's global hardening: it inherits
// DNSSEC= and DNSOverTLS= from resolved.conf, and the daemon's resolver
// signs nothing and speaks plain DNS, so a box with DNSSEC=yes or
// DNSOverTLS=yes failed every .vibe lookup ("DNSSEC validation failed:
// no-signature" — reproduced in a VM). mDNS/LLMNR are meaningless on a dummy
// link. dnssec is required; the other three tolerate a resolved built
// without the feature ('-' prefix).
//
// listen must already be canonical (canonicalLinuxDNSListen); as a second
// line of defense anything that could break out of a unit line — whitespace,
// control characters, systemd's '%' specifiers — is replaced by the default.
func renderDNSUnit(ipPath, resolvectlPath, listen string) string {
	if strings.ContainsAny(listen, " \t\r\n%;\\\"'$") {
		listen = linuxDNSListen
	}
	return fmt.Sprintf(`# Managed by vibe — do not edit. Removed by `+"`vibe uninstall`"+`.
[Unit]
Description=local.vibe DNS routing (*.vibe → %[3]s via %[4]s)
After=systemd-resolved.service
Wants=systemd-resolved.service
PartOf=systemd-resolved.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-%[1]s link delete dev %[4]s
ExecStart=%[1]s link add dev %[4]s type dummy
ExecStart=%[1]s link set dev %[4]s up
ExecStart=%[1]s addr add %[5]s dev %[4]s
ExecStart=%[2]s dns %[4]s %[3]s
ExecStart=%[2]s domain %[4]s ~vibe
ExecStart=%[2]s default-route %[4]s false
ExecStart=%[2]s dnssec %[4]s no
ExecStart=-%[2]s dnsovertls %[4]s no
ExecStart=-%[2]s mdns %[4]s no
ExecStart=-%[2]s llmnr %[4]s no
ExecStop=-%[1]s link delete dev %[4]s

[Install]
WantedBy=multi-user.target systemd-resolved.service
`, ipPath, resolvectlPath, listen, linuxDNSLink, linuxDNSLinkAddr)
}

// renderNMUnmanagedConf keeps NetworkManager's hands off vibe0. `+=`, not
// `=`: NM conf.d keys are last-file-wins, so a plain assignment from this
// late-sorting file would *replace* every unmanaged-devices list before it —
// the user's docker0/virbr*/wireguard exclusions, Ubuntu's
// 10-globally-managed-devices.conf — and the reload in setup would hand those
// links to NM. Verified with `NetworkManager --print-config` on Fedora.
func renderNMUnmanagedConf() string {
	return "# Managed by vibe — do not edit. Removed by `vibe uninstall`.\n" +
		"[keyfile]\nunmanaged-devices+=interface-name:" + linuxDNSLink + "\n"
}

// renderUserUnit is the daemon's systemd user unit.
//
// KillMode=process is load-bearing: systemd's default (control-group) kills
// every process in the unit's cgroup on stop/restart — including the managed
// dev servers the daemon spawned. On macOS those survive a daemon restart and
// are re-adopted (autostart.go); without this, every `vibe dev` would kill
// them all. Restart=always mirrors the LaunchAgent's KeepAlive; an
// intentional `vibe daemon stop` goes through systemctl, which doesn't
// trigger a restart.
func renderUserUnit(binary, logPath string) string {
	return fmt.Sprintf(`# Managed by vibe — do not edit. Removed by `+"`vibe uninstall`"+`.
[Unit]
Description=local.vibe daemon

[Service]
ExecStart=%[1]s serve
Restart=always
RestartSec=1
KillMode=process
StandardOutput=append:%[2]s
StandardError=append:%[2]s

[Install]
WantedBy=default.target
`, systemdEscapeExec(binary), systemdEscapeSpecifiers(logPath))
}

// systemdEscapeSpecifiers doubles '%', which systemd expands as a specifier
// (%h, %d, …) in most unit settings, StandardOutput=append: included.
func systemdEscapeSpecifiers(p string) string {
	return strings.ReplaceAll(p, "%", "%%")
}

// systemdEscapeExec makes a path safe as an ExecStart program: '%'
// specifiers and '$' variable expansion are doubled, and a path containing
// whitespace is double-quoted (systemd splits ExecStart on whitespace).
func systemdEscapeExec(p string) string {
	p = strings.ReplaceAll(systemdEscapeSpecifiers(p), "$", "$$")
	if strings.ContainsAny(p, " \t") {
		return `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return p
}

// parseSystemdVersion pulls the major version out of `systemctl --version`'s
// first line ("systemd 255 (255.4-1ubuntu8.18)"). Zero when unparseable.
func parseSystemdVersion(out string) int {
	line, _, _ := strings.Cut(out, "\n")
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "systemd" {
		return 0
	}
	n := 0
	for _, c := range f[1] {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// resolvConfUsesStub reports whether resolv.conf content points at
// systemd-resolved's stub listener. Per-link routing only applies to lookups
// that go through resolved; a static resolv.conf naming another server
// bypasses it entirely.
func resolvConfUsesStub(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" && (f[1] == "127.0.0.53" || f[1] == "127.0.0.54") {
			return true
		}
	}
	return false
}
