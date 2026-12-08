#!/bin/bash
# Builds the Linux version (beta) for amd64 and arm64. Runs anywhere.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-0.2.0}"
LDFLAGS="-s -w -X secondshift/internal/brand.Version=$VERSION"
[[ -n "${SITE_URL:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.SiteURL=$SITE_URL"
[[ -n "${STRIPE_PAYMENT_LINK:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.StripePaymentLink=$STRIPE_PAYMENT_LINK"
[[ -n "${GITHUB_REPOSITORY:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.Repo=$GITHUB_REPOSITORY"
mkdir -p dist
for ARCH in amd64 arm64; do
  D="dist/linux-$ARCH"
  rm -rf "$D"; mkdir -p "$D"
  GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$D/secondshift" ./cmd/secondshift
  cp assets/png/logo-256.png "$D/second-shift.png"
  tar -czf "dist/second-shift-linux-$ARCH.tar.gz" -C "$D" secondshift second-shift.png
  echo "Built dist/second-shift-linux-$ARCH.tar.gz"
done
