package cmd

import (
	"strings"
	"testing"
)

func TestRenderRedirectRulesetUsesConfiguredPortsAndNumericPriority(t *testing.T) {
	got := renderRedirectRuleset(8080, 8443)
	for _, want := range []string{
		"tcp dport 80 redirect to :8080",
		"tcp dport 443 redirect to :8443",
		"priority -100;",
		// atomic replace: declare, delete, redefine — in that order
		"table inet vibe\ndelete table inet vibe\ntable inet vibe {",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ruleset missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "dstnat") {
		t.Error("ruleset uses the dstnat keyword, which needs nftables >= 1.0.9 on an output hook")
	}
	if strings.Contains(got, "7999") || strings.Contains(got, "7443") {
		t.Error("ruleset contains default ports despite custom ones being passed")
	}
}

func TestRenderRedirectUnit(t *testing.T) {
	got := renderRedirectUnit("/usr/sbin/nft", 7999, 7443)
	for _, want := range []string{
		"ExecStart=/usr/sbin/nft -f " + linuxRedirectRuleset,
		"After=nftables.service",
		"ExecStop=-/usr/sbin/nft delete table inet vibe",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit missing %q:\n%s", want, got)
		}
	}
	// A root unit must never exec the (usually user-writable) vibe binary.
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "Exec") && !strings.Contains(line, "=/usr/sbin/nft ") && !strings.Contains(line, "=-/usr/sbin/nft ") {
			t.Errorf("root unit runs something other than nft: %q", line)
		}
	}
}

// nftables.service flushes the whole ruleset on start and on reload; the
// drop-in must re-load vibe's table after both, and must not break
// nftables if our file is missing (the leading "-").
func TestRenderNFTDropInReloadsAfterStartAndReload(t *testing.T) {
	got := renderNFTDropIn("/usr/sbin/nft")
	for _, want := range []string{
		"[Service]",
		"ExecStartPost=-/usr/sbin/nft -f " + linuxRedirectRuleset,
		"ExecReload=-/usr/sbin/nft -f " + linuxRedirectRuleset,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("drop-in missing %q:\n%s", want, got)
		}
	}
	// An empty "ExecReload=" would reset nftables' own reload command.
	if strings.Contains(got, "ExecReload=\n") {
		t.Error("drop-in resets nftables' ExecReload")
	}
}

func TestRenderDNSUnitKeepsOtherLookupsOffTheLink(t *testing.T) {
	got := renderDNSUnit("/usr/sbin/ip", "/usr/bin/resolvectl", "127.0.0.1:5354")
	for _, want := range []string{
		"link add dev vibe0 type dummy",
		"addr add 192.0.2.1/32 dev vibe0",
		"resolvectl dns vibe0 127.0.0.1:5354",
		"resolvectl domain vibe0 ~vibe",
		// without this the link could become a default route and the daemon
		// would sit in the path of every DNS lookup on the machine
		"resolvectl default-route vibe0 false",
		"ExecStop=-/usr/sbin/ip link delete dev vibe0",
		// a hardened resolved.conf (DNSSEC=yes / DNSOverTLS=yes) would
		// otherwise fail every .vibe lookup against the unsigned resolver
		"resolvectl dnssec vibe0 no",
		"resolvectl dnsovertls vibe0 no",
		"resolvectl mdns vibe0 no",
		"resolvectl llmnr vibe0 no",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit missing %q:\n%s", want, got)
		}
	}
}

func TestRenderUserUnitKeepsManagedChildrenAcrossRestarts(t *testing.T) {
	got := renderUserUnit("/usr/local/bin/vibe", "/home/u/.vibe/daemon.log")
	for _, want := range []string{
		"ExecStart=/usr/local/bin/vibe serve",
		"KillMode=process",
		"Restart=always",
		"StandardOutput=append:/home/u/.vibe/daemon.log",
		"WantedBy=default.target",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit missing %q:\n%s", want, got)
		}
	}
	if got := renderUserUnit("/opt/my tools/vibe", "/l"); !strings.Contains(got, `ExecStart="/opt/my tools/vibe" serve`) {
		t.Errorf("path with a space not quoted:\n%s", got)
	}
	// systemd expands %specifiers and $VARS; a literal path must survive.
	got = renderUserUnit("/home/u/bin%dev/v$x", "/home/u/50%/daemon.log")
	if !strings.Contains(got, "ExecStart=/home/u/bin%%dev/v$$x serve") || !strings.Contains(got, "append:/home/u/50%%/daemon.log") {
		t.Errorf("%% or $ not escaped:\n%s", got)
	}
}

func TestParseSystemdVersion(t *testing.T) {
	for in, want := range map[string]int{
		"systemd 255 (255.4-1ubuntu8.18)\n+PAM +AUDIT": 255,
		"systemd 249 (249.11-0ubuntu3.12)":             249,
		"systemd 256.7\n":                              256,
		"":                                             0,
		"not systemd":                                  0,
	} {
		if got := parseSystemdVersion(in); got != want {
			t.Errorf("parseSystemdVersion(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestResolvConfUsesStub(t *testing.T) {
	stub := "# This is /run/systemd/resolve/stub-resolv.conf\nnameserver 127.0.0.53\noptions edns0 trust-ad\nsearch .\n"
	if !resolvConfUsesStub(stub) {
		t.Error("stub resolv.conf not recognized")
	}
	if resolvConfUsesStub("nameserver 192.168.1.1\n# nameserver 127.0.0.53\n") {
		t.Error("static resolv.conf (stub only in a comment) misread as using resolved")
	}
}

// NM conf.d is last-file-wins per key: a plain "=" would wipe every earlier
// unmanaged-devices list (docker0, virbr*, Ubuntu's globally-managed file).
func TestRenderNMUnmanagedConfAppends(t *testing.T) {
	got := renderNMUnmanagedConf()
	if !strings.Contains(got, "unmanaged-devices+=interface-name:vibe0") {
		t.Errorf("must append with +=, got:\n%s", got)
	}
	if strings.Contains(got, "unmanaged-devices=") {
		t.Errorf("plain assignment replaces other conf.d lists:\n%s", got)
	}
}
