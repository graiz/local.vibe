#!/bin/bash
set -e

# local.vibe setup — checks dependencies, builds, installs, and opens the dashboard.

RED='\033[0;31m'
GREEN='\033[0;32m'
DIM='\033[0;90m'
BOLD='\033[1m'
RESET='\033[0m'

step() { echo -e "\n${BOLD}$1${RESET}"; }
ok()   { echo -e "  ${GREEN}✓${RESET} $1"; }
info() { echo -e "  ${DIM}$1${RESET}"; }
fail() { echo -e "  ${RED}✗ $1${RESET}"; exit 1; }

echo -e "${BOLD}local.vibe${RESET} — friendly names for local dev servers"

OS="$(uname -s)"

# ── Homebrew (macOS) ──────────────────────────────────────
if [[ "$OS" == "Darwin" ]]; then
step "Checking Homebrew..."
if command -v brew &>/dev/null; then
  ok "Homebrew installed"
else
  info "Installing Homebrew..."
  /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
  # Add brew to PATH for this session
  if [[ -f /opt/homebrew/bin/brew ]]; then
    eval "$(/opt/homebrew/bin/brew shellenv)"
  elif [[ -f /usr/local/bin/brew ]]; then
    eval "$(/usr/local/bin/brew shellenv)"
  fi
  command -v brew &>/dev/null || fail "Homebrew installation failed"
  ok "Homebrew installed"
fi
fi

# ── Go ────────────────────────────────────────────────────
step "Checking Go..."
if command -v go &>/dev/null; then
  ok "Go $(go version | awk '{print $3}' | sed 's/go//') installed"
elif [[ "$OS" != "Darwin" ]]; then
  fail "Go not found — install it (https://go.dev/dl, or your distro's golang package) and re-run"
else
  info "Installing Go via Homebrew..."
  brew install go
  command -v go &>/dev/null || fail "Go installation failed"
  ok "Go installed"
fi

# ── Build ─────────────────────────────────────────────────
step "Building vibe..."
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"
go build -o vibe .
# Sign with this Mac's own signing identity if it has one, so macOS keeps
# vibe's privacy grants (camera, Documents, Local Network) across updates.
./vibe codesign ./vibe || true
ok "Built successfully"

# ── Install binary ────────────────────────────────────────
step "Installing binary..."
if [[ "$OS" == "Darwin" ]]; then
  INSTALL_DIR="/opt/homebrew/bin"
  [[ -d "$INSTALL_DIR" ]] || INSTALL_DIR="/usr/local/bin"
else
  # User-owned, so `vibe dev` can swap the binary without sudo.
  INSTALL_DIR="$HOME/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi
# Copy beside, then rename into place: never rewrite the installed binary in
# place — a running daemon executes it, and macOS kills a signed binary that
# changes under it.
{ cp vibe "$INSTALL_DIR/vibe.new" && mv -f "$INSTALL_DIR/vibe.new" "$INSTALL_DIR/vibe"; } 2>/dev/null \
  || { sudo cp vibe "$INSTALL_DIR/vibe.new" && sudo mv -f "$INSTALL_DIR/vibe.new" "$INSTALL_DIR/vibe"; } \
  || { sudo rm -f "$INSTALL_DIR/vibe.new"; fail "Could not install to $INSTALL_DIR/vibe"; }
ok "Installed to $INSTALL_DIR/vibe"
if [[ "$OS" != "Darwin" && -e /usr/local/bin/vibe ]]; then
  info "An older /usr/local/bin/vibe exists — remove it (sudo rm /usr/local/bin/vibe) so it doesn't shadow $INSTALL_DIR/vibe"
fi
if [[ "$OS" != "Darwin" && ":$PATH:" != *":$INSTALL_DIR:"* ]]; then
  info "$INSTALL_DIR is not on your PATH yet — open a new login shell, or add it to your shell profile"
fi

# ── System setup (requires sudo) ─────────────────────────
step "Configuring DNS and port forwarding..."
info "This requires sudo to install DNS routing, port forwarding rules, and the local CA."
sudo "$INSTALL_DIR/vibe" setup
ok "System configured"

# ── Start daemon ──────────────────────────────────────────
step "Starting daemon..."
"$INSTALL_DIR/vibe" daemon start 2>/dev/null || true
ok "Daemon running"

# ── Done ──────────────────────────────────────────────────
echo ""
echo -e "${GREEN}${BOLD}Setup complete!${RESET}"
echo ""
echo -e "  Dashboard:  ${BOLD}https://local.vibe${RESET}"
echo -e "  Add routes, manage services, and get per-project setup instructions there."
echo ""

# Open the dashboard
# (On Linux, `vibe setup` already offered to open it.)
if [[ "$OS" == "Darwin" ]] && command -v open &>/dev/null; then
  open https://local.vibe
fi
