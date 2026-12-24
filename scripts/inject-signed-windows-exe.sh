#!/usr/bin/env bash
# Used as temporary windows.signCommand during GitHub Actions Stage 2 packaging:
# replaces freshly compiled MyDouyin.exe with the SignPath-signed binary from
# Stage 1 before mygo builds the NSIS installer, .tar.gz update archive, and
# .delta patches. Uninstall.exe and the outer setup installer are left untouched
# here because the outer setup installer is signed in Stage 3 via SignPath.
set -euo pipefail

target=${1:?usage: inject-signed-windows-exe.sh <file-path>}
signed_dir=${SIGNPATH_SIGNED_EXE_DIR:?SIGNPATH_SIGNED_EXE_DIR must be set}

base=$(basename "$target")
if [[ $base != "MyDouyin.exe" ]]; then
  exit 0
fi

case "$target" in
  *windows-amd64*) arch="amd64" ;;
  *windows-arm64*) arch="arm64" ;;
  *)
    printf 'inject-signed-windows-exe: cannot determine arch from %s\n' "$target" >&2
    exit 1
    ;;
esac

signed_exe="$signed_dir/windows-$arch/MyDouyin.exe"
if [[ ! -f $signed_exe ]]; then
  printf 'inject-signed-windows-exe: missing signed binary %s\n' "$signed_exe" >&2
  exit 1
fi

# Verify the replacement actually carries a PE Authenticode certificate table
# unless running in an explicit dry-run test fixture.
if [[ ${SIGNPATH_ALLOW_UNSIGNED_TEST:-0} != 1 ]]; then
  python3 - "$signed_exe" <<'PY'
import struct, sys

path = sys.argv[1]
with open(path, "rb") as f:
    dos = f.read(64)
    if len(dos) < 64 or dos[:2] != b"MZ":
        raise SystemExit(f"{path}: not a PE executable")
    pe = struct.unpack_from("<I", dos, 0x3C)[0]
    f.seek(pe)
    hdr = f.read(26)
    if len(hdr) < 26 or hdr[:4] != b"PE\x00\x00":
        raise SystemExit(f"{path}: invalid PE header")
    opt_size = struct.unpack_from("<H", hdr, 20)[0]
    magic = struct.unpack_from("<H", hdr, 24)[0]
    dirs = 96 if magic == 0x10B else 112 if magic == 0x20B else -1
    if dirs < 0 or opt_size < dirs + 40:
        raise SystemExit(f"{path}: unsupported PE optional header")
    f.seek(pe + 24 + dirs - 4)
    data = f.read(44)
    count = struct.unpack_from("<I", data, 0)[0]
    cert_size = struct.unpack_from("<I", data, 4 + 4 * 8 + 4)[0]
    if count <= 4 or cert_size == 0:
        raise SystemExit(f"{path}: missing Authenticode signature")
PY
fi

cp -f "$signed_exe" "$target"
printf 'Injected SignPath-signed %s (%s)\n' "$base" "$arch"
