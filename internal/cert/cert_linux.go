//go:build linux

package cert

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"github.com/graiz/local.vibe/internal/systool"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Linux has no single trust store API. Distros ship one of three toolchains,
// detected by probing for the binary (not by parsing /etc/os-release — the
// binary is what matters, and probing stays honest on derivatives):
//
//   - update-ca-certificates: Debian/Ubuntu — anchors in
//     /usr/local/share/ca-certificates, and only files ending in .crt count.
//     openSUSE ships a tool by the same name built on p11-kit that reads
//     /etc/pki/trust/anchors instead and ignores the Debian dir, so a
//     same-named binary isn't enough to pick the anchor location.
//   - update-ca-trust: Fedora/RHEL (/etc/pki/ca-trust/source/anchors) and
//     Arch (/etc/ca-certificates/trust-source/anchors).
//   - p11-kit `trust anchor`: the fallback.
//
// This covers curl, Go, Python, Node (with --use-openssl-ca) and the system
// store generally. Chrome and Firefox read NSS databases instead; cmd's
// Linux setup handles those per user. Adapted from PR #17 (@glengerbush).

// linuxAnchorStem names the anchor file vibe installs, so uninstall removes
// exactly its own file and nothing that merely shares the CA's subject.
const linuxAnchorStem = "local-vibe"

// debianAnchor is the update-ca-certificates anchor path.
var debianAnchor = "/usr/local/share/ca-certificates/" + linuxAnchorStem + ".crt"

// suseAnchorDir is openSUSE's anchor dir, read by its update-ca-certificates.
var suseAnchorDir = "/etc/pki/trust/anchors"

// p11AnchorCopy is the root-owned copy of the CA handed to p11-kit's
// `trust anchor --store/--remove`, which take a path. Never the path under the
// user's home: root would re-read a file the user can swap after validation
// (store a different cert, or block on a FIFO), and at uninstall the user's
// file would choose which anchor root removes.
var p11AnchorCopy = "/etc/vibe/" + linuxAnchorStem + ".pem"

// trustAnchorDirs are the update-ca-trust anchor dirs, Fedora/RHEL then Arch.
var trustAnchorDirs = []string{
	"/etc/pki/ca-trust/source/anchors",
	"/etc/ca-certificates/trust-source/anchors",
}

// TrustCA installs certsDir/ca.pem into the system trust store. Requires root.
func TrustCA(certsDir string) error {
	caPath := filepath.Join(certsDir, "ca.pem")
	caPEM, err := caAnchorPEM(caPath)
	if err != nil {
		return err
	}

	if tool, err := systool.Path("update-ca-certificates"); err == nil {
		if st, err := os.Stat(suseAnchorDir); err == nil && st.IsDir() {
			dst := filepath.Join(suseAnchorDir, linuxAnchorStem+".pem")
			if err := os.WriteFile(dst, caPEM, 0644); err != nil {
				return fmt.Errorf("install CA to %s: %w", dst, err)
			}
			return runTrustTool(tool)
		}
		if err := os.MkdirAll(filepath.Dir(debianAnchor), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(debianAnchor, caPEM, 0644); err != nil {
			return fmt.Errorf("install CA to %s: %w", debianAnchor, err)
		}
		return runTrustTool(tool)
	}

	if tool, err := systool.Path("update-ca-trust"); err == nil {
		for _, dir := range trustAnchorDirs {
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				continue
			}
			dst := filepath.Join(dir, linuxAnchorStem+".pem")
			if err := os.WriteFile(dst, caPEM, 0644); err != nil {
				return fmt.Errorf("install CA to %s: %w", dst, err)
			}
			return runTrustTool(tool, "extract")
		}
	}

	if tool, err := systool.Path("trust"); err == nil {
		if err := os.MkdirAll(filepath.Dir(p11AnchorCopy), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(p11AnchorCopy, caPEM, 0644); err != nil {
			return fmt.Errorf("stage CA for p11-kit: %w", err)
		}
		return runTrustTool(tool, "anchor", "--store", p11AnchorCopy)
	}

	return fmt.Errorf("no supported CA trust tool found (need update-ca-certificates, update-ca-trust, or p11-kit's `trust`)")
}

// UntrustCA reverses TrustCA. Best-effort and converging: whichever path the
// install took, every vibe anchor that exists is removed.
func UntrustCA(certsDir string) error {
	var errs []string
	if _, err := os.Stat(debianAnchor); err == nil {
		if err := os.Remove(debianAnchor); err != nil {
			errs = append(errs, err.Error())
		} else if tool, err := systool.Path("update-ca-certificates"); err == nil {
			// --fresh rebuilds the bundle from scratch so the removed anchor
			// is actually dropped from /etc/ssl/certs.
			if err := runTrustTool(tool, "--fresh"); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	if dst := filepath.Join(suseAnchorDir, linuxAnchorStem+".pem"); fileExistsLinux(dst) {
		if err := os.Remove(dst); err != nil {
			errs = append(errs, err.Error())
		} else if tool, err := systool.Path("update-ca-certificates"); err == nil {
			if err := runTrustTool(tool); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	removed := false
	for _, dir := range trustAnchorDirs {
		dst := filepath.Join(dir, linuxAnchorStem+".pem")
		if _, err := os.Stat(dst); err == nil {
			if err := os.Remove(dst); err != nil {
				errs = append(errs, err.Error())
			} else {
				removed = true
			}
		}
	}
	if removed {
		if tool, err := systool.Path("update-ca-trust"); err == nil {
			if err := runTrustTool(tool, "extract"); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	// p11-kit: removal by the root-owned copy it was stored from (never the
	// user's file — see p11AnchorCopy).
	if fileExistsLinux(p11AnchorCopy) {
		if tool, err := systool.Path("trust"); err == nil {
			_ = exec.Command(tool, "anchor", "--remove", p11AnchorCopy).Run()
		}
		if err := os.Remove(p11AnchorCopy); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// caAnchorPEM reads the CA and returns it re-encoded as a single CERTIFICATE
// block — refusing anything that isn't a CA certificate. TrustCA runs as root
// and ca.pem sits in the user's home, so the path could be a symlink to a
// root-only file (/etc/shadow); copying its bytes verbatim into a 0644
// anchor would publish them. Only a parsed certificate is ever written.
func caAnchorPEM(caPath string) ([]byte, error) {
	data, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("read CA: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("%s is not a PEM certificate", caPath)
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !c.IsCA {
		return nil, fmt.Errorf("%s is not a CA certificate", caPath)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes}), nil
}

func runTrustTool(tool string, args ...string) error {
	out, err := exec.Command(tool, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w — %s", filepath.Base(tool), strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func fileExistsLinux(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
