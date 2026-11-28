# Linux support — design & plan

Status: in progress on `feat/linux` (worktree `.worktrees/linux`).
Supersedes PR #17 ("Add linux install and uninstall", @glengerbush).

## Decision: rebuild, harvesting PR #17's research

PR #17 forked from main in May 2026 and touches the exact files main has
since restructured (`setup_shared.go`, the sudo/home helpers, `doctor`'s
per-OS repair hook, configured-port plumbing). A rebase would rewrite most of
it anyway, and several of its choices need to change:

| PR #17 | Problem | Here |
|---|---|---|
| nft `priority dstnat` | needs nftables ≥ 1.0.9 (not Ubuntu 22.04 / Debian 12) | numeric `priority -100` |
| hardcoded 7999/7443/5354 | daemon ports are configurable | `configuredDaemonPortsIn` like macOS/Windows |
| `vibe uninstall` deletes the binary | no other platform does; surprising | leave the binary, like macOS/Windows |
| its own copies of sudo/chown/config helpers | drift from main's shared ones | `setup_unix.go` shared with macOS |
| no `doctor --fix`, no `vibe dev` restart, no daemon start/stop hook | Linux half-integrated | systemd user unit wired into all three |
| relies on `lsof` | not installed on minimal Debian/Fedora/Arch | procfs (`listen_linux.go`) |
| nft table lost when nftables.service starts/restarts/reloads (`flush ruleset`) | silent breakage | drop-in on `nftables.service` re-loads our table after each + doctor repair |

What we keep (credited with a `Co-authored-by` trailer): the dummy-link
DNS routing trick, the distro-probing CA trust logic, and NSS handling.

### DNS: verified in a VM, not reasoned about

Ubuntu 24.04 (systemd 255), Lima VM:

- **Global drop-in** (`resolved.conf.d`: `DNS=127.0.0.1:5354`, `Domains=~vibe`)
  resolves `*.vibe`, **but leaks every lookup** (github.com, …) to vibe's
  resolver: the global scope is a default route. Rejected — DNS would depend
  on the daemon being up.
- **Per-link on a dummy interface** (`vibe0`, `192.0.2.1/32` so the scope
  activates; `resolvectl dns vibe0 127.0.0.1:<port>`, `domain vibe0 ~vibe`,
  `default-route vibe0 false`): `*.vibe` → 127.0.0.1, **zero non-vibe
  queries** reach the daemon, survives a `systemd-resolved` restart, and with
  the daemon down ordinary DNS is unaffected while `.vibe` fails fast.
  Chosen. (`lo` can't be used: resolvectl refuses loopback links.)
- Port-suffixed DNS servers need systemd ≥ 246 (Ubuntu 22.04+, Debian 12+,
  Fedora, Arch). Setup checks and refuses below that.
- No systemd-resolved (Debian 12 desktop default, some Arch): setup stops with
  a clear message rather than half-installing. dnsmasq fallback is a
  possible follow-up, not v1.

## Architecture on Linux

Browser → systemd-resolved (`~vibe` on `vibe0` → daemon's embedded resolver
on `127.0.0.1:5354`) → nftables `table inet vibe` output-hook redirect
(80 → HTTP port, 443 → TLS port, loopback only) → daemon → app.

Installed by `sudo vibe setup`, each reversed by `vibe uninstall`:

| Artifact | Owner | Purpose |
|---|---|---|
| `/etc/systemd/system/vibe-dns.service` | root | oneshot: create `vibe0`, apply resolvectl per-link config |
| `/etc/vibe/redirect.nft` + `/etc/systemd/system/vibe-redirect.service` | root | oneshot: load/delete `table inet vibe`; ports baked in at setup |
| `/etc/systemd/system/nftables.service.d/90-vibe.conf` | root | re-load our table after nftables.service start/reload |
| `~/.local/bin/vibe` | user | the binary; user-owned so `vibe dev` needs no sudo |
| CA in system store + `~/.pki/nssdb` (+ Firefox profiles) | root / user | browser trust |
| `~/.config/systemd/user/vibe.service` | user | the daemon, started at login |
| `~/.vibe/config.json` | user | TLS on, DNS on with listen `127.0.0.1:5354` |

Neither root unit executes the `vibe` binary — they run `ip`, `resolvectl`
and `nft` against root-owned files — so there is no staged-helper problem
like macOS's `vibe-pf` (a root unit exec'ing a user-writable binary is a
privilege escalation).

## Parts

0. **Test harness** — Lima VMs (Ubuntu 24.04 primary; Debian 12 and Fedora
   for distro coverage). `go test ./...` runs in the VM against the read-only
   mounted worktree. ✅
1. **Refactor, no behavior change** — sudo/home/chown/skill helpers move from
   `setup_darwin.go` to `setup_unix.go` (`darwin || linux`). ✅
2. **lsof-free daemon on Linux** — `pidsListeningOnPort` / `listenPortOfPIDs`
   read `/proc/net/tcp{,6}` + `/proc/<pid>/fd`; lsof stays on macOS. ✅
3. **Daemon lifecycle** — systemd user unit; `tryPlatformDaemonStart/Stop`,
   `vibe dev` restarts via `systemctl --user restart`.
4. **DNS** — `vibe-dns.service` as above; setup verifies resolution.
5. **Redirect** — nft ruleset + unit with numeric priority, configured ports,
   tied to `nftables.service` restarts; `doctor --fix` restarts the unit.
6. **CA trust** — system store (update-ca-certificates / update-ca-trust /
   trust), NSS db for Chrome, Firefox profiles via certutil.
7. **Uninstall** — reverse every artifact; never delete the binary.
8. **Doctor** — Linux redirect repair, resolv.conf-stub check.
9. **Docs** — README, CLAUDE.md, FUTURE_PLAN.md; close PR #17 with credit.
10. **CI (stretch)** — GitHub's ubuntu runners have systemd-resolved: run a
    real `sudo vibe setup` → curl `https://x.vibe` → `vibe uninstall` job.
