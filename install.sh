#!/bin/sh
# Second Shift installer for macOS and Linux.
#   curl -fsSL https://<site>/install.sh | sh
# Downloads the latest release from GitHub, installs it for this user,
# connects Claude Code (if you use it) and starts the app.
# Nothing is sent anywhere except the GitHub download.
set -eu

REPO="${SECONDSHIFT_REPO:-__REPO__}"
BASE="${SECONDSHIFT_BASE:-https://github.com/$REPO/releases/latest/download}"

say() { printf '%s\n' "$*"; }
fail() { printf 'Second Shift install failed: %s\n' "$*" >&2; exit 1; }

# (The check is split so the release step's substitution leaves it alone.)
if [ -z "${SECONDSHIFT_BASE:-}" ] && [ "$REPO" = "__""REPO__" ]; then
  fail "this copy of install.sh has no download address. Use the command on the website."
fi
command -v curl >/dev/null 2>&1 || fail "curl is needed."
command -v tar >/dev/null 2>&1 || fail "tar is needed."

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t secondshift)
trap 'rm -rf "$TMP"' EXIT INT TERM

OS=$(uname -s)
case "$OS" in
Darwin)
  MAJOR=$(sw_vers -productVersion | cut -d. -f1)
  [ "$MAJOR" -ge 13 ] || fail "macOS 13 (Ventura) or newer is needed."
  say "Downloading Second Shift for Mac..."
  curl -fSL --progress-bar "$BASE/second-shift-macos.tar.gz" -o "$TMP/app.tar.gz" || fail "download failed."
  tar -xzf "$TMP/app.tar.gz" -C "$TMP"
  [ -d "$TMP/Second Shift.app" ] || fail "the download looks damaged."

  if [ -w /Applications ]; then DEST="/Applications"; else DEST="$HOME/Applications"; mkdir -p "$DEST"; fi
  APP="$DEST/Second Shift.app"
  BIN="$APP/Contents/MacOS/secondshift"

  # Stop a running copy first, and let it put sleep settings back.
  if [ -x "$BIN" ]; then
    osascript -e 'tell application "Second Shift" to quit' >/dev/null 2>&1 || true
    sleep 2
    pkill -f "^$BIN\$" >/dev/null 2>&1 || true
    pkill -f "^$BIN watchdog" >/dev/null 2>&1 || true
    "$BIN" restore </dev/null >/dev/null 2>&1 || true
  fi
  rm -rf "$APP"
  mv "$TMP/Second Shift.app" "$APP"
  # Files fetched with curl carry no quarantine flag; clear it anyway in
  # case a browser download was copied over this one.
  xattr -dr com.apple.quarantine "$APP" >/dev/null 2>&1 || true
  ;;
Linux)
  case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    *) fail "this processor ($(uname -m)) is not supported." ;;
  esac
  command -v systemd-inhibit >/dev/null 2>&1 || fail "systemd-inhibit was not found. The Linux version needs systemd."
  say "Downloading Second Shift for Linux (beta)..."
  curl -fSL --progress-bar "$BASE/second-shift-linux-$ARCH.tar.gz" -o "$TMP/app.tar.gz" || fail "download failed."
  tar -xzf "$TMP/app.tar.gz" -C "$TMP"
  DEST="${XDG_DATA_HOME:-$HOME/.local/share}/second-shift"
  BIN="$DEST/secondshift"
  if [ -x "$BIN" ]; then
    # Only the tray app (no arguments) and its watchdog, not `secondshift run` jobs.
    pkill -f "^$BIN\$" >/dev/null 2>&1 || true
    pkill -f "^$BIN watchdog" >/dev/null 2>&1 || true
    sleep 1
    "$BIN" restore </dev/null >/dev/null 2>&1 || true
  fi
  mkdir -p "$DEST"
  install -m 0755 "$TMP/secondshift" "$BIN"
  install -m 0644 "$TMP/second-shift.png" "$DEST/second-shift.png"
  APPS="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
  mkdir -p "$APPS"
  cat > "$APPS/second-shift.desktop" <<DESK
[Desktop Entry]
Type=Application
Name=Second Shift
Comment=Keeps your laptop working with the lid closed while AI agents run
Exec="$BIN"
Icon=$DEST/second-shift.png
Terminal=false
Categories=Utility;
DESK
  ;;
*) fail "this system ($OS) is not supported. Windows users: see the website." ;;
esac

# A `secondshift` command for the terminal.
mkdir -p "$HOME/.local/bin"
ln -sf "$BIN" "$HOME/.local/bin/secondshift"

# Connect Claude Code if it is set up on this computer.
if [ -d "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" ]; then
  if "$BIN" hooks install </dev/null >/dev/null 2>&1; then
    say "Connected to Claude Code."
  else
    say "Could not connect to Claude Code automatically. You can do it from the menu later."
  fi
fi

if [ "$OS" = Darwin ]; then
  if ! sudo -n -l /usr/bin/pmset -a disablesleep 0 >/dev/null 2>&1; then
    say ""
    say "One-time step: macOS will ask for your password so Second Shift may"
    say "turn lid sleep off and on. It can change that one setting and nothing else."
    "$BIN" setup </dev/null || say "Setup was skipped. Choose \"Finish setup\" in the menu bar when you are ready."
  fi
  open "$APP"
  say ""
  say "Done. Second Shift is in your menu bar (look for the moon)."
else
  nohup "$BIN" </dev/null >/dev/null 2>&1 &
  say ""
  say "Done. Second Shift is running in your system tray."
fi
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) say "Tip: add ~/.local/bin to your PATH to use the secondshift command." ;; esac
