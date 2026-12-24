#!/usr/bin/env bash
# Desktop-only release wrapper: builds Desktop artifacts (never Android TV),
# publishes to Cloudflare R2 + GitHub Releases (+ optional Linux Companion and
# Cloudflare Pages site), and optionally closes fixed desktop issues.
#
# Usage:
#   scripts/release-desktop.sh [options]
#
# Options:
#   --dry-run             Print planned actions without mutating remotes
#   --skip-build          Skip build-release.sh and publish an existing release dir
#   --with-companion      Also build & publish Linux Companion (publish-companion-linux.sh)
#   --no-site             Skip Cloudflare Pages docs/ deployment
#   --platform <list>     Override target platforms passed to build-release.sh
#   --release-dir <dir>   Use an existing release directory (implies --skip-build)
#   --signpath            Build & sign Windows via GitHub Actions SignPath (release-signing)
#   --windows-signing-policy <policy>
#                         SignPath policy for Windows CI build (test-signing | release-signing)
#   --windows-run-id <id> Reuse signed Windows artifacts from an existing windows-sign.yml run
#   --r2-only             Publish to Cloudflare R2 only
#   --github-only         Publish to GitHub Releases only
#   --no-prune            Skip R2 pruning after upload
#   --close-issues        Close fixed-in-main desktop issues via scripts/ops/close-fixed.sh
#   -h, --help            Show this help
set -euo pipefail

repo=${MYDOUYIN_REPO:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
build_root="$repo/build.noindex"
gh_repo=${GH_REPO:-margbug01/MyDouyin}

dry_run=0
skip_build=0
with_companion=0
no_site=0
r2_only=0
github_only=0
no_prune=0
close_issues=0
platform_override=""
release_dir=""
windows_signing_policy=""
windows_run_id=""

die() { printf 'release-desktop: %s\n' "$*" >&2; exit 1; }

usage() {
  sed -n '2,25p' "$0"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --dry-run) dry_run=1 ;;
    --skip-build) skip_build=1 ;;
    --with-companion) with_companion=1 ;;
    --no-site) no_site=1 ;;
    --r2-only) r2_only=1 ;;
    --github-only) github_only=1 ;;
    --no-prune) no_prune=1 ;;
    --close-issues) close_issues=1 ;;
    --signpath) windows_signing_policy="release-signing" ;;
    --windows-signing-policy)
      [[ $# -ge 2 ]] || die "missing value for --windows-signing-policy"
      windows_signing_policy=$2; shift ;;
    --windows-signing-policy=*)
      windows_signing_policy=${1#*=} ;;
    --windows-run-id)
      [[ $# -ge 2 ]] || die "missing value for --windows-run-id"
      windows_run_id=$2; shift ;;
    --windows-run-id=*)
      windows_run_id=${1#*=} ;;
    --platform)
      [[ $# -ge 2 ]] || die "missing value for --platform"
      platform_override=$2; shift ;;
    --platform=*)
      platform_override=${1#*=} ;;
    --release-dir)
      [[ $# -ge 2 ]] || die "missing value for --release-dir"
      release_dir=$2; shift ;;
    --release-dir=*)
      release_dir=${1#*=} ;;
    *)
      die "unknown option: $1" ;;
  esac
  shift
done

if [[ -n $windows_signing_policy && $windows_signing_policy != "release-signing" && $windows_signing_policy != "test-signing" ]]; then
  die "invalid --windows-signing-policy: $windows_signing_policy (want release-signing or test-signing)"
fi

if [[ $r2_only -eq 1 && $github_only -eq 1 ]]; then
  die "--r2-only and --github-only cannot be used together"
fi

if [[ -n $release_dir ]]; then
  skip_build=1
  if [[ $release_dir != /* ]]; then
    release_dir="$PWD/$release_dir"
  fi
fi

[[ -f "$repo/mygo.json" ]] || die "mygo.json not found in $repo"
version=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' "$repo/mygo.json")
[[ -n $version ]] || die "could not determine version from $repo/mygo.json"

printf '==> Desktop release v%s\n' "$version"

build_script="$script_dir/build-release.sh"
if [[ -x "$repo/scripts/build-release.sh" ]]; then
  build_script="$repo/scripts/build-release.sh"
fi

publish_script="$script_dir/publish-release.sh"
if [[ -x "$repo/scripts/publish-release.sh" ]]; then
  publish_script="$repo/scripts/publish-release.sh"
fi

companion_script="$script_dir/publish-companion-linux.sh"
if [[ -x "$repo/scripts/publish-companion-linux.sh" ]]; then
  companion_script="$repo/scripts/publish-companion-linux.sh"
fi

use_signpath_windows=0
if [[ -n $windows_signing_policy || -n $windows_run_id ]]; then
  use_signpath_windows=1
fi

merge_signed_windows() {
  local target_dir=$1
  local win_dir=$2
  [[ -d "$win_dir/windows-amd64" && -d "$win_dir/windows-arm64" ]] || die "signed Windows artifact missing windows-amd64 or windows-arm64 in $win_dir"
  [[ -f "$win_dir/SHA256SUMS" ]] || die "signed Windows artifact missing SHA256SUMS in $win_dir"

  if [[ -f "$target_dir/SOURCE_COMMIT" && -f "$win_dir/SOURCE_COMMIT" ]]; then
    local local_sha win_sha
    local_sha=$(tr -d '[:space:]' < "$target_dir/SOURCE_COMMIT")
    win_sha=$(tr -d '[:space:]' < "$win_dir/SOURCE_COMMIT")
    [[ $local_sha == "$win_sha" ]] || die "SOURCE_COMMIT mismatch: local=$local_sha windows-ci=$win_sha"
  fi

  if [[ ${SIGNPATH_ALLOW_UNSIGNED_TEST:-0} != 1 ]]; then
    python3 - \
      "$win_dir/windows-amd64/MyDouyin.exe" \
      "$win_dir/windows-arm64/MyDouyin.exe" \
      "$win_dir/windows-amd64/mydouyin-setup-${version}-amd64.exe" \
      "$win_dir/windows-arm64/mydouyin-setup-${version}-arm64.exe" <<'PY'
import struct, sys
for path in sys.argv[1:]:
    with open(path, "rb") as f:
        dos = f.read(64)
        if len(dos) < 64 or dos[:2] != b"MZ":
            raise SystemExit(f"{path}: not a PE executable")
        pe = struct.unpack_from("<I", dos, 0x3C)[0]
        f.seek(pe)
        hdr = f.read(26)
        if len(hdr) < 26 or hdr[:4] != b"PE\x00\x00":
            raise SystemExit(f"{path}: invalid PE header")
        magic = struct.unpack_from("<H", hdr, 24)[0]
        dirs = 96 if magic == 0x10B else 112 if magic == 0x20B else -1
        if dirs < 0:
            raise SystemExit(f"{path}: unsupported PE optional header")
        f.seek(pe + 24 + dirs - 4)
        data = f.read(44)
        count = struct.unpack_from("<I", data, 0)[0]
        cert_size = struct.unpack_from("<I", data, 4 + 4 * 8 + 4)[0]
        if count <= 4 or cert_size == 0:
            raise SystemExit(f"{path}: missing Authenticode signature")
PY
  fi

  rm -rf "$target_dir/windows-amd64" "$target_dir/windows-arm64"
  cp -R "$win_dir/windows-amd64" "$target_dir/windows-amd64"
  cp -R "$win_dir/windows-arm64" "$target_dir/windows-arm64"

  python3 - "$target_dir/SHA256SUMS" "$win_dir/SHA256SUMS" <<'PY'
import pathlib, sys
dest = pathlib.Path(sys.argv[1])
win_src = pathlib.Path(sys.argv[2])

def parse(p):
    out = {}
    if not p.exists():
        return out
    for line in p.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line:
            continue
        digest, name = line.split(None, 1)
        out[name.lstrip("*")] = digest
    return out

merged = {
    name: digest
    for name, digest in parse(dest).items()
    if not (
        name == "install.ps1"
        or name.endswith(".exe")
        or "-windows-" in name
    )
}
merged.update(parse(win_src))
dest.write_text("".join(f"{merged[k]}  {k}\n" for k in sorted(merged)), encoding="utf-8")
PY
}

win_stage_tmp=""
cleanup_win_tmp() {
  if [[ -n $win_stage_tmp ]]; then
    rm -rf "$win_stage_tmp"
  fi
}
trap cleanup_win_tmp EXIT

if [[ $use_signpath_windows -eq 1 && -z $windows_run_id && -z ${SIGNPATH_WINDOWS_ARTIFACT_DIR:-} ]]; then
  command -v gh >/dev/null 2>&1 || die "gh CLI is required for --signpath / --windows-signing-policy"
  if [[ $dry_run -eq 1 ]]; then
    printf '[dry-run] gh workflow run windows-sign.yml -R %s --ref main -f signing_policy=%s\n' "$gh_repo" "$windows_signing_policy"
  else
    head_sha=$(git -C "$repo" rev-parse HEAD)
    origin_main=$(git -C "$repo" rev-parse origin/main 2>/dev/null || true)
    if [[ -n $origin_main && $head_sha != "$origin_main" ]]; then
      die "HEAD ($head_sha) differs from origin/main ($origin_main); push main before running SignPath Windows CI"
    fi
    printf '==> Triggering GitHub Actions windows-sign.yml (%s) for %s\n' "$windows_signing_policy" "${head_sha:0:12}"
    before_id=$(gh run list -R "$gh_repo" -w windows-sign.yml -L 1 --json databaseId --jq '.[0].databaseId // 0')
    gh workflow run windows-sign.yml -R "$gh_repo" --ref main -f signing_policy="$windows_signing_policy"
    for _ in $(seq 1 30); do
      windows_run_id=$(gh run list -R "$gh_repo" -w windows-sign.yml -L 5 --json databaseId,headSha \
        --jq "map(select(.databaseId > ${before_id} and .headSha == \"${head_sha}\")) | .[0].databaseId // \"\"")
      [[ -n $windows_run_id ]] && break
      sleep 2
    done
    [[ -n $windows_run_id ]] || die "could not locate newly triggered windows-sign.yml run for $head_sha"
    printf '==> Started windows-sign.yml run #%s (building non-Windows locally in parallel)\n' "$windows_run_id"
  fi
fi

if [[ $skip_build -eq 0 ]]; then
  build_args=()
  if [[ -n $platform_override ]]; then
    build_args+=(--platform "$platform_override")
  elif [[ $use_signpath_windows -eq 1 ]]; then
    build_args+=(--platform "darwin/arm64,darwin/amd64,linux/amd64")
  fi
  if [[ $dry_run -eq 1 ]]; then
    printf '[dry-run] %s %s\n' "$build_script" "${build_args[*]:-(default desktop platforms)}"
  else
    "$build_script" ${build_args[@]+"${build_args[@]}"}
    release_dir=$(ls -dt "$build_root"/release-* 2>/dev/null | head -n 1 || true)
  fi
fi

if [[ -z $release_dir ]]; then
  release_dir=$(ls -dt "$build_root"/release-* 2>/dev/null | head -n 1 || true)
fi

if [[ $use_signpath_windows -eq 1 ]]; then
  if [[ $dry_run -eq 1 ]]; then
    printf '[dry-run] watch & download windows-signed-v%s from run %s and merge into release dir\n' "$version" "${windows_run_id:-<triggered>}"
  else
    [[ -n $release_dir && -d $release_dir ]] || die "release directory not found for merging signed Windows artifacts"
    if [[ -n ${SIGNPATH_WINDOWS_ARTIFACT_DIR:-} ]]; then
      win_dir=$SIGNPATH_WINDOWS_ARTIFACT_DIR
    else
      command -v gh >/dev/null 2>&1 || die "gh CLI is required to download signed Windows artifacts"
      printf '==> Waiting for windows-sign.yml run #%s (approve signing requests in SignPath if using release-signing)\n' "$windows_run_id"
      gh run watch "$windows_run_id" -R "$gh_repo" --exit-status
      win_stage_tmp=$(mktemp -d "${TMPDIR:-/tmp}/mydouyin-win-signed.XXXXXX")
      gh run download "$windows_run_id" -R "$gh_repo" -n "windows-signed-v${version}" -D "$win_stage_tmp"
      win_dir=$win_stage_tmp
    fi
    merge_signed_windows "$release_dir" "$win_dir"
    printf '==> Merged SignPath-signed Windows artifacts into %s\n' "$release_dir"
  fi
fi

pub_args=(--version "$version")
[[ $dry_run -eq 1 ]] && pub_args+=(--dry-run)
# The site takes install-companion.sh from the latest release, which has none
# until the companion is published below: the index deploys the site last.
[[ $no_site -eq 1 || $with_companion -eq 1 ]] && pub_args+=(--no-site)
[[ $r2_only -eq 1 ]] && pub_args+=(--r2-only)
[[ $github_only -eq 1 ]] && pub_args+=(--github-only)
[[ $no_prune -eq 1 ]] && pub_args+=(--no-prune)

if [[ $dry_run -eq 1 && $skip_build -eq 0 && ( -z $release_dir || ! -d $release_dir ) ]]; then
  printf '[dry-run] %s %s <built-release-dir>\n' "$publish_script" "${pub_args[*]}"
else
  [[ -n $release_dir && -d $release_dir ]] || die "release directory not found (pass --release-dir or run without --skip-build)"
  "$publish_script" "${pub_args[@]}" "$release_dir"
fi

if [[ $with_companion -eq 1 ]]; then
  comp_args=(--version "$version")
  [[ $dry_run -eq 1 ]] && comp_args+=(--dry-run)
  [[ $r2_only -eq 1 ]] && comp_args+=(--r2-only)
  [[ $github_only -eq 1 ]] && comp_args+=(--github-only)
  if [[ $dry_run -eq 1 ]]; then
    printf '[dry-run] %s %s\n' "$companion_script" "${comp_args[*]}"
  else
    "$companion_script" "${comp_args[@]}"
  fi
fi

# Last: the index lists the manifests uploaded above.
if [[ $r2_only -eq 0 ]]; then
  if [[ $dry_run -eq 1 ]]; then
    printf '[dry-run] sign and publish the release index\n'
  else
    "$repo/scripts/publish-release-index.sh" ||
      printf 'release-desktop: the release is out, but its index or a mirror is not right; run scripts/publish-release-index.sh again\n' >&2
  fi
fi

if [[ $close_issues -eq 1 ]]; then
  close_script="$repo/scripts/ops/close-fixed.sh"
  if [[ ! -x $close_script ]]; then
    close_script="$script_dir/ops/close-fixed.sh"
  fi
  if [[ -x $close_script ]]; then
    if [[ $dry_run -eq 1 ]]; then
      "$close_script" desktop "$version" --dry-run
    else
      "$close_script" desktop "$version"
    fi
  else
    printf 'release-desktop: skipping --close-issues (%s not found)\n' "$close_script" >&2
  fi
fi

printf '==> Desktop release v%s finished\n' "$version"
