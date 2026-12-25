#!/bin/bash
# Signs the index of the release files (docs/mydouyin/release-index.json) and
# publishes it everywhere apps read it from, then checks every mirror against
# it. Run after anything it lists changed: the release scripts do, and so must
# a push to mydouyin-plugins.
set -euo pipefail

repo=${MYDOUYIN_REPO:-$(cd "$(dirname "$0")/.." && pwd)}
file=docs/mydouyin/release-index.json
dry_run=0
mirrors=""

die() { printf 'publish-release-index: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOT'
Usage: scripts/publish-release-index.sh [options]

Options:
  --mirrors <a,b>  List these GitHub mirrors instead of the current ones, to
                   replace one that died without releasing the app
  --dry-run        Sign into a temporary file and check the mirrors only
  -h, --help       Show this help
EOT
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --dry-run) dry_run=1 ;;
    --mirrors)
      [[ $# -ge 2 ]] || die "missing value for --mirrors"
      mirrors=$2; shift ;;
    --mirrors=*) mirrors=${1#*=} ;;
    *) die "unknown option: $1" ;;
  esac
  shift
done

cd "$repo"
work=$(mktemp -d "${TMPDIR:-/tmp}/mydouyin-relindex.XXXXXX")
trap 'rm -rf "$work"' EXIT
go build -o "$work/relindex" ./cmd/relindex

if [[ $dry_run -eq 1 ]]; then
  if [[ -f $file ]]; then cp "$file" "$work/index.json"; fi
  "$work/relindex" build -out "$work/index.json" ${mirrors:+-mirrors "$mirrors"}
  "$work/relindex" check -index "$work/index.json" || true
  exit 0
fi

"$work/relindex" build -out "$file" ${mirrors:+-mirrors "$mirrors"}
"$repo/scripts/publish-site.sh"

# GitHub Pages, jsDelivr and the mirrors serve main.
if [[ $(git branch --show-current) == main ]]; then
  git add "$file"
  git commit -q -m "chore(release): sign the release index" --only -- "$file"
  git push -q origin main
  curl -fsS --max-time 20 "https://purge.jsdelivr.net/gh/margbug01/MyDouyin@main/$file" >/dev/null ||
    printf 'publish-release-index: jsDelivr was not purged and may lag by hours\n' >&2
else
  printf 'publish-release-index: not on main: commit %s there, or only the site has it\n' "$file" >&2
fi

# GitHub serves the plugins' old index for up to 5 minutes after a push, and
# the mirrors with it.
for try in 1 2 3 4 5 6; do
  if "$work/relindex" check -index "$file"; then exit 0; fi
  if [[ $try -lt 6 ]]; then
    printf 'publish-release-index: again in 60 s, mirrors cache for a while\n'
    sleep 60
  fi
done
die "some mirrors do not serve the release, see above"
