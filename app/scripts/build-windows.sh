#!/bin/bash
# Builds the Windows version from macOS or Linux (no Windows machine needed).
# Produces two programs per architecture:
#   "Second Shift.exe"  the tray app (no console window)
#   secondshift.exe     the command-line tool used by Claude Code hooks and `run`
#
# Optional: an app icon and version info inside the .exe files. Generate them
# once with go-winres (https://github.com/tc-hib/go-winres):
#   go install github.com/tc-hib/go-winres@latest
#   go-winres make --in winres/winres.json --out cmd/secondshift/rsrc
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-0.2.0}"
LDFLAGS="-s -w -X secondshift/internal/brand.Version=$VERSION"
[[ -n "${SITE_URL:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.SiteURL=$SITE_URL"
[[ -n "${STRIPE_PAYMENT_LINK:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.StripePaymentLink=$STRIPE_PAYMENT_LINK"
[[ -n "${GITHUB_REPOSITORY:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.Repo=$GITHUB_REPOSITORY"
for ARCH in amd64 arm64; do
  OUT="dist/windows-$ARCH/Second Shift"
  rm -rf "dist/windows-$ARCH"; mkdir -p "$OUT"
  GOOS=windows GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o "$OUT/Second Shift.exe" ./cmd/secondshift
  GOOS=windows GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/secondshift.exe" ./cmd/secondshift
  cp packaging/windows/README.txt "$OUT/README.txt"
  (cd "dist/windows-$ARCH" && rm -f "../second-shift-windows-$ARCH.zip" && zip -qr "../second-shift-windows-$ARCH.zip" "Second Shift")
  echo "Built dist/second-shift-windows-$ARCH.zip"
done
