#!/bin/bash
# Builds "Second Shift.app" (universal: Apple Silicon + Intel) on a Mac.
#
#   ./scripts/build-mac.sh                 # ad-hoc signed, for testing on this Mac
#   SIGN_ID="Developer ID Application: Your Name (TEAMID)" \
#   NOTARY_PROFILE=secondshift ./scripts/build-mac.sh   # signed + notarized, for release
#
# Needs: Xcode Command Line Tools (xcode-select --install) and Go 1.26+.
# NOTARY_PROFILE is a keychain profile made once with:
#   xcrun notarytool store-credentials secondshift --apple-id you@example.com --team-id TEAMID
# Or use an App Store Connect API key instead (what the release workflow does):
#   NOTARY_KEY=/path/AuthKey_XXXX.p8 NOTARY_KEY_ID=XXXX NOTARY_ISSUER=uuid
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-0.2.0}"
MIN_MACOS="${MIN_MACOS:-13.0}"   # Go 1.27+ needs macOS 13 Ventura
OUT=dist/macos
APP="$OUT/Second Shift.app"
LDFLAGS="-s -w -X secondshift/internal/brand.Version=$VERSION"
[[ -n "${SITE_URL:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.SiteURL=$SITE_URL"
[[ -n "${STRIPE_PAYMENT_LINK:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.StripePaymentLink=$STRIPE_PAYMENT_LINK"
[[ -n "${GITHUB_REPOSITORY:-}" ]] && LDFLAGS="$LDFLAGS -X secondshift/internal/brand.Repo=$GITHUB_REPOSITORY"

[[ "$(uname)" == "Darwin" ]] || { echo "Run this on a Mac."; exit 1; }
command -v go >/dev/null || { echo "Install Go first: https://go.dev/dl/"; exit 1; }

rm -rf "$OUT"; mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"

echo "Building arm64 and amd64..."
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET="$MIN_MACOS"
GOARCH=arm64 CC="clang -arch arm64"  go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/secondshift-arm64" ./cmd/secondshift
GOARCH=amd64 CC="clang -arch x86_64" go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/secondshift-amd64" ./cmd/secondshift
lipo -create -output "$APP/Contents/MacOS/secondshift" "$OUT/secondshift-arm64" "$OUT/secondshift-amd64"
rm "$OUT/secondshift-arm64" "$OUT/secondshift-amd64"

sed -e "s/__VERSION__/$VERSION/g" -e "s/__MIN_MACOS__/$MIN_MACOS/g" packaging/macos/Info.plist > "$APP/Contents/Info.plist"
cp assets/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
plutil -lint "$APP/Contents/Info.plist" >/dev/null

if [[ -n "${SIGN_ID:-}" ]]; then
  echo "Signing with: $SIGN_ID"
  security find-identity -v -p codesigning || true
  codesign --force --options runtime --timestamp --sign "$SIGN_ID" "$APP"
else
  echo "No SIGN_ID: ad-hoc signing (fine for your own Mac, not for sharing)."
  codesign --force --sign - "$APP"
fi
codesign --verify --strict --verbose=2 "$APP"

NOTARY=()
if [[ -n "${NOTARY_KEY:-}" ]]; then
  NOTARY=(--key "$NOTARY_KEY" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER")
elif [[ -n "${NOTARY_PROFILE:-}" ]]; then
  NOTARY=(--keychain-profile "$NOTARY_PROFILE")
fi

ZIP="$OUT/Second-Shift-$VERSION-mac.zip"
ditto -c -k --keepParent "$APP" "$ZIP"

if [[ -n "${SIGN_ID:-}" && ${#NOTARY[@]} -gt 0 ]]; then
  echo "Notarizing (takes a few minutes)..."
  xcrun notarytool submit "$ZIP" "${NOTARY[@]}" --wait --timeout 45m
  xcrun stapler staple "$APP"
  rm "$ZIP"; ditto -c -k --keepParent "$APP" "$ZIP"
  spctl --assess --type execute --verbose "$APP"
fi

# The archive the one-line installer downloads (curl + tar don't set the
# quarantine flag, so no Gatekeeper prompt for the ad-hoc signed app).
tar -czf "$OUT/second-shift-macos.tar.gz" -C "$OUT" "Second Shift.app"

# A simple drag-to-Applications disk image.
DMG="$OUT/second-shift-macos.dmg"
STAGE="$(mktemp -d)"
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
hdiutil create -quiet -volname "Second Shift" -srcfolder "$STAGE" -ov -format UDZO "$DMG"
rm -rf "$STAGE"
if [[ -n "${SIGN_ID:-}" ]]; then
  codesign --force --timestamp --sign "$SIGN_ID" "$DMG"
  if [[ ${#NOTARY[@]} -gt 0 ]]; then
    xcrun notarytool submit "$DMG" "${NOTARY[@]}" --wait --timeout 45m
    xcrun stapler staple "$DMG"
    spctl --assess --type open --context context:primary-signature --verbose "$DMG"
  fi
fi

echo
echo "Done:"
echo "  $APP"
echo "  $ZIP"
echo "  $DMG"
echo "  $OUT/second-shift-macos.tar.gz"
