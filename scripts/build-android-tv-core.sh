#!/usr/bin/env bash
# Build libmydouyin_core.so, the Android TV app's Go core (cmd/tvcore), for
# arm64-v8a, armeabi-v7a and x86_64, check that each is an ELF shared library
# exporting the three CoreBridge JNI functions, and copy them into
# tv/android/app/src/main/jniLibs/<abi>/.
#
# Usage:
#   ./scripts/build-android-tv-core.sh [--abi arm64-v8a|armeabi-v7a|x86_64]... [--out DIR] [--no-copy]
#
# Environment: GO (default: go on PATH, else ~/.local/bin/go), ANDROID_NDK_HOME
# (default: the newest NDK under $ANDROID_HOME/ndk or
# /opt/homebrew/share/android-commandlinetools/ndk), ANDROID_API (default 23).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

ABIS=()
OUT="$ROOT/build.noindex/android-tv-core"
COPY=1
while [[ $# -gt 0 ]]; do
	case "$1" in
	--abi) ABIS+=("$2"); shift 2 ;;
	--out) OUT="$2"; shift 2 ;;
	--no-copy) COPY=0; shift ;;
	-h|--help) sed -n '2,13p' "$0"; exit 0 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done
[[ ${#ABIS[@]} -gt 0 ]] || ABIS=(arm64-v8a armeabi-v7a x86_64)

GO="${GO:-$(command -v go || true)}"
[[ -n "$GO" ]] || GO="$HOME/.local/bin/go"
[[ -x "$GO" ]] || { echo "go not found (set GO=...)" >&2; exit 1; }

if [[ -z "${ANDROID_NDK_HOME:-}" ]]; then
	for base in "${ANDROID_HOME:-}/ndk" /opt/homebrew/share/android-commandlinetools/ndk "$HOME/Library/Android/sdk/ndk"; do
		[[ -d "$base" ]] || continue
		ANDROID_NDK_HOME="$(ls -d "$base"/*/ 2>/dev/null | sort -V | tail -1)"
		ANDROID_NDK_HOME="${ANDROID_NDK_HOME%/}"
		[[ -n "$ANDROID_NDK_HOME" ]] && break
	done
fi
[[ -d "${ANDROID_NDK_HOME:-}" ]] || { echo "Android NDK not found (set ANDROID_NDK_HOME)" >&2; exit 1; }
API="${ANDROID_API:-23}"

case "$(uname -s)" in
Darwin) HOST=darwin-x86_64 ;; # the NDK ships one universal macOS toolchain
Linux) HOST=linux-x86_64 ;;
*) echo "unsupported host $(uname -s)" >&2; exit 1 ;;
esac
TC="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/$HOST/bin"
READELF="$TC/llvm-readelf"
OBJDUMP="$TC/llvm-objdump"

# Android 8-10 kill 32-bit apps with SIGSYS on any *_time64 syscall: the
# app seccomp filter follows the Android release, not the kernel. Go
# picks futex_time64/timer_settime64 on 32-bit Linux when the kernel is
# 5.1+ (or its version can't be parsed), so a newer kernel under
# Android 9 crashes on the first futex (#224). Bionic's LP32 time_t is
# 32-bit, so the classic syscalls are allowed on every Android release.
# This overlay pins the runtime to them for the armeabi-v7a build.
write_time32_overlay() {
	local dir="$1" goroot src
	goroot="$("$GO" env GOROOT)"
	src="$goroot/src/runtime/os_linux32.go"
	[[ -f "$src" ]] || { echo "missing $src" >&2; exit 1; }
	mkdir -p "$dir"
	perl -0777 -pe '
		$n += s/^var use64bitsTimeOn32bits bool$/const use64bitsTimeOn32bits = false/m;
		$n += s/^func configure64bitsTimeOn32BitsArchitectures\(\) \{\n.*?^\}$/func configure64bitsTimeOn32BitsArchitectures() {}/ms;
		END { exit($n == 2 ? 0 : 1) }
	' "$src" >"$dir/os_linux32.go" || {
		echo "$src no longer matches the time32 overlay; update write_time32_overlay" >&2
		exit 1
	}
	printf '{"Replace":{"%s":"%s"}}\n' "$src" "$dir/os_linux32.go" >"$dir/overlay.json"
}

# Fail if any `svc #0` is fed a 32-bit *_time64 syscall number (403-423,
# e.g. 422 futex_time64, 409 timer_settime64) that Android 8-10 kill.
check_no_time64_syscalls() {
	local so="$1" bad="" imm
	while read -r imm; do
		if ((imm >= 403 && imm <= 423)); then bad+=" $((imm))"; fi
	done < <("$OBJDUMP" -d --triple=armv7 --no-show-raw-insn "$so" | awk '
		/\tmovw?\tr7, #/ { sub(/.*r7, #/, ""); sub(/[^0-9a-fx].*/, ""); imm = $0; next }
		/\tsvc\t#0x0/ && imm != "" { print imm }
		{ imm = "" }')
	[[ -z "$bad" ]] || { echo "$so issues *_time64 syscalls:$bad (SIGSYS on Android 8-10)" >&2; exit 1; }
}

SYMBOLS=(
	Java_dev_margbug_mydouyin_tv_core_CoreBridge_startCore
	Java_dev_margbug_mydouyin_tv_core_CoreBridge_stopCore
	Java_dev_margbug_mydouyin_tv_core_CoreBridge_trimMemory
)

build() {
	local abi="$1" goarch cc goarm="" overlay=()
	local dir="$OUT/$abi" so="$OUT/$abi/libmydouyin_core.so"
	case "$abi" in
	arm64-v8a) goarch=arm64; cc="$TC/aarch64-linux-android${API}-clang" ;;
	armeabi-v7a)
		goarch=arm; goarm=7; cc="$TC/armv7a-linux-androideabi${API}-clang"
		write_time32_overlay "$dir/go-overlay"
		overlay=(-overlay "$dir/go-overlay/overlay.json")
		;;
	x86_64) goarch=amd64; cc="$TC/x86_64-linux-android${API}-clang" ;;
	*) echo "unsupported ABI $abi" >&2; exit 2 ;;
	esac
	[[ -x "$cc" ]] || { echo "missing $cc" >&2; exit 1; }
	mkdir -p "$dir"
	echo "==> $abi ($goarch, API $API)"
	# 16 KB pages: Android 15+ devices load only 16 KB-aligned libraries.
	# Android 6.0+ (API 23+) supports packed dynamic relocations (DT_ANDROID_REL/RELA),
	# shrinking the ~2.5 MiB .rela.dyn table in Go c-shared DSOs; API 22 keeps classic RELA.
	local extld="-Wl,-z,max-page-size=16384"
	if (( API >= 23 )); then
		extld+=",--pack-dyn-relocs=android"
	fi
	CGO_ENABLED=1 GOOS=android GOARCH="$goarch" GOARM="$goarm" CC="$cc" \
		"$GO" build -trimpath -buildmode=c-shared ${overlay[@]+"${overlay[@]}"} \
		-ldflags "-s -w -extldflags=$extld" \
		-o "$so" ./cmd/tvcore
	rm -f "$dir/libmydouyin_core.h"

	local header
	header="$("$READELF" -h "$so")"
	grep -q 'Type:[[:space:]]*DYN' <<<"$header" || { echo "$so is not an ELF shared library" >&2; exit 1; }
	local syms
	syms="$("$READELF" --dyn-syms -W "$so" | awk '$5=="GLOBAL" && $7!="UND" {print $8}' | grep '^Java_' | sort)"
	local want
	want="$(printf '%s\n' "${SYMBOLS[@]}" | sort)"
	if [[ "$syms" != "$want" ]]; then
		echo "$so exports:" >&2; echo "$syms" >&2
		echo "want:" >&2; echo "$want" >&2
		exit 1
	fi
	local align
	align="$("$READELF" -lW "$so" | awk '$1=="LOAD" {print $NF}' | sort -u)"
	[[ "$align" == "0x4000" ]] || { echo "$so LOAD alignment $align, want 0x4000" >&2; exit 1; }
	[[ "$goarch" != arm ]] || check_no_time64_syscalls "$so"
	echo "    $(du -h "$so" | cut -f1)  $so  (3 JNI symbols, 16 KB aligned)"

	if [[ $COPY == 1 ]]; then
		local dst="$ROOT/tv/android/app/src/main/jniLibs/$abi"
		mkdir -p "$dst"
		cp "$so" "$dst/libmydouyin_core.so"
		echo "    -> ${dst#$ROOT/}/libmydouyin_core.so"
	fi
}

if [[ ${#ABIS[@]} -le 1 ]]; then
	for abi in "${ABIS[@]}"; do
		build "$abi"
	done
	exit 0
fi

log_dir="$(mktemp -d "${TMPDIR:-/tmp}/mydouyin-tvcore-logs.XXXXXX")"
trap 'rm -rf "$log_dir"' EXIT
pids=()
for abi in "${ABIS[@]}"; do
	build "$abi" >"$log_dir/$abi.log" 2>&1 &
	pids+=("$!")
done

rc=0
for i in "${!ABIS[@]}"; do
	if ! wait "${pids[$i]}"; then
		rc=1
	fi
	cat "$log_dir/${ABIS[$i]}.log"
done
exit "$rc"
