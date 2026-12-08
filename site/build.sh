#!/bin/bash
# Copies the site into an output folder, ready to publish, with the
# repository, site address and Stripe link filled in. Used by the website
# workflow; also works locally:  REPO=owner/name ./site/build.sh /tmp/out
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="${1:?usage: build.sh OUTPUT_DIR}"
REPO="${REPO:-${GITHUB_REPOSITORY:-}}"
[[ -n "$REPO" ]] || { echo "Set REPO=owner/name"; exit 1; }
OWNER="${REPO%%/*}"; NAME="${REPO#*/}"
LOWER_OWNER="$(printf %s "$OWNER" | tr A-Z a-z)"
SITE="${CUSTOM_SITE_URL:-https://$LOWER_OWNER.github.io/$NAME/}"
[[ "$SITE" == */ ]] || SITE="$SITE/"
STRIPE="${STRIPE_PAYMENT_LINK:-}"

rm -rf "$OUT"; mkdir -p "$OUT"
cp -R "$ROOT/site/." "$OUT/"
rm -f "$OUT/build.sh"
sed "s|__REPO__|$REPO|" "$ROOT/install.sh" > "$OUT/install.sh"
sed "s|__REPO__|$REPO|" "$ROOT/install.ps1" > "$OUT/install.ps1"

python3 - "$OUT" "$REPO" "$SITE" "$STRIPE" <<'PY'
import pathlib, re, sys
out, repo, site, stripe = sys.argv[1:]
cfg = pathlib.Path(out, "assets/js/config.js")
s = cfg.read_text()
s = s.replace('REPO: "REPLACE_ME/second-shift"', 'REPO: "%s"' % repo)
s = s.replace('SITE_URL: ""', 'SITE_URL: "%s"' % site)
if stripe.startswith("https://"):
    s = s.replace('"https://buy.stripe.com/REPLACE_ME"', '"%s"' % stripe)
cfg.write_text(s)
# Canonical and share links point at the real address.
for f in pathlib.Path(out).glob("*.html"):
    t = f.read_text().replace("https://secondshift.app/", site)
    f.write_text(t)
for name in ("sitemap.xml", "robots.txt"):
    f = pathlib.Path(out, name)
    if f.exists():
        f.write_text(f.read_text().replace("https://secondshift.app/", site))
PY
echo "Site built in $OUT for $SITE"
