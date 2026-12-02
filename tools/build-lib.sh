#!/bin/bash
# Build native `gk-capi` `ship` and/or `diag` libraries (and optional `ref-*` binaries) into `lib/`.
#
# Why two library variants exist:
# - `ship`: release library distributed to Go apps (minimal feature set; honors `GK_ENGINE`).
# - `diag`: release library with `--features diag` enabled (adds the headless offscreen
#   test runner, scripted frame stepping, pixel readback, and protocol diagnostic hooks used
#   by `gates/`). Always built against `gpui-fast`.
#
# Usage:
#   tools/build-lib.sh [ship] [diag|diag-shared]  build ship, diag (shared+static), or diag-shared (shared only)
#   tools/build-lib.sh symbols ref-NAME           build unstripped library and ref binary into dist/symbols/
#
# Environment variables:
#   GK_ENGINE          `gpui-fast` (default) or `gpui` (passes `--no-default-features` for `ship`)
#   GK_REFS            set to 1 to also compile `gk-ref` reference binaries alongside `gk-capi`
#   GK_TARGET          Linux glibc-pinned target passed to `tools/zigbuild.sh`
#                      (e.g. `x86_64-unknown-linux-gnu.2.28` for portable release binaries)
#   GK_MAC_TARGETS     space-separated macOS Rust targets compiled and joined with `lipo`
#                      (default: `aarch64-apple-darwin x86_64-apple-darwin`)
#   MACOSX_DEPLOYMENT_TARGET  minimum macOS version embedded in `LC_BUILD_VERSION` (default: `11.0`)
#   GK_LIB_OUT         output directory (default: `lib`)
#   GK_JOBS            optional `cargo -j` parallelism cap
#   GK_LICENCES        set to 0 to skip running `tools/licences.py` (default: 1)
#
# Per-platform artifact outputs in `$GK_LIB_OUT/<variant>/`:
# - Linux:   `libgouikit.so`, `libgouikit_static.a` (with LTO bitcode sections stripped for Go
#            1.27.4+ `#cgo LDFLAGS` scanning), plus `ref-*` when `GK_REFS=1`.
# - macOS:   universal `libgouikit.dylib` (install name `@rpath/libgouikit.dylib`, ad-hoc
#            re-signed after `install_name_tool`) and universal `libgouikit_static.a` (with
#            `__LLVM` bitcode sections stripped from each slice before `lipo`).
# - Windows: MSVC-built `gouikit.dll` + `gouikit.dll.lib`, GNU-ABI `libgouikit_static.a`
#            compiled with `-Zfunction-sections=yes` and stripped of `.llvmbc`/`.llvmcmd`/`.drectve`,
#            and `libgouikit_sys.a` (Windows API import lib copied from `windows_x86_64_gnu`).
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd); cd "$repo"
# Clear any inherited target-dir overrides so outputs always land under the workspace `target/`
# directory where the copy steps below expect them.
unset CARGO_TARGET_DIR CARGO_BUILD_TARGET_DIR
case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=macos; export MACOSX_DEPLOYMENT_TARGET=${MACOSX_DEPLOYMENT_TARGET:-11.0}
    read -r -a mac_targets <<< "${GK_MAC_TARGETS:-aarch64-apple-darwin x86_64-apple-darwin}" ;;
  MINGW*|MSYS*|CYGWIN*) os=windows ;;
  *) echo "build-lib.sh: unknown system $(uname -s)" >&2; exit 2 ;;
esac
out=${GK_LIB_OUT:-lib}
py=$(command -v python3 || command -v python)
[ $# -gt 0 ] || set -- ship diag
if [ "$1" = symbols ]; then
  # Build unstripped release binaries (overriding Cargo's release strip setting) so
  # `tools/profile/sampler.c` and `tools/profile/symbolize.py` can resolve Rust symbols.
  ref=${2:?usage: build-lib.sh symbols ref-NAME}
  cargo rustc --release --locked -p gk-capi --lib -- -C strip=none
  cargo rustc --release --locked -p gk-ref --bin "$ref" -- -C strip=none
  rm -rf dist/symbols; mkdir -p dist/symbols; cp target/release/libgouikit.so "target/release/$ref" dist/symbols/
  ls -l dist/symbols; exit 0
fi
jobs=(); [ -z "${GK_JOBS:-}" ] || jobs=(-j "$GK_JOBS")
rd=target/release
build=(cargo build)
refs=(); [ "${GK_REFS:-0}" != 1 ] || refs=(-p gk-ref)
engine=${GK_ENGINE:-gpui-fast}
case "$engine" in gpui-fast|gpui) ;; *) echo "build-lib.sh: GK_ENGINE is gpui-fast or gpui" >&2; exit 2 ;; esac
export GK_ENGINE=$engine
if [ $os = linux ]; then
  export GK_TARGET=${GK_TARGET:-}
  if [ -n "$GK_TARGET" ]; then
    # On Linux release builds, routing through tools/zigbuild.sh links against an older glibc
    # symbol table (e.g. 2.28) instead of the build host's system glibc.
    [ -n "${GK_ZIG:-}" ] || GK_ZIG=$(tools/zigbuild.sh fetch-zig "${GK_ZIG_HOME:-$repo/target/toolchain}")
    export GK_ZIG
    rd=$(tools/zigbuild.sh outdir); build=(tools/zigbuild.sh build)
    echo "build-lib: Linux for $GK_TARGET with $("$GK_ZIG" version 2>/dev/null | sed 's/^/zig /') and $(cargo-zigbuild --version)"
  fi
fi
# ThinLTO needs LLVM bitcode during cargo compilation; llvm-objcopy below strips residual
# bitcode sections from libgouikit_static.a so Go 1.27.4+ `#cgo LDFLAGS` scanning accepts it.
find_objcopy() {
  local sysroot bin
  sysroot=$(rustc --print sysroot 2>/dev/null || true)
  if [ -n "$sysroot" ]; then
    bin=$(find "$sysroot/lib/rustlib" -maxdepth 3 \( -name llvm-objcopy -o -name llvm-objcopy.exe \) 2>/dev/null | head -n 1)
    if [ -n "$bin" ]; then echo "$bin"; return 0; fi
  fi
  if command -v llvm-objcopy > /dev/null 2>&1; then command -v llvm-objcopy; return 0; fi
  if [ "$os" != macos ] && command -v objcopy > /dev/null 2>&1; then command -v objcopy; return 0; fi
  echo "build-lib.sh: need llvm-objcopy (run 'rustup component add llvm-tools') to strip bitcode from libgouikit_static.a" >&2
  return 1
}
for v in "$@"; do
  shared_only=0
  dir=$v
  case "$v" in
    ship) feats=(); [ "$engine" = gpui ] && feats=(--no-default-features) ;;
    diag) feats=(--features diag) ;;
    diag-shared) dir=diag; feats=(--features diag); shared_only=1 ;;
    *) echo "build-lib.sh: VARIANT is ship, diag, or diag-shared" >&2; exit 2 ;;
  esac
  start=$(date +%s)
  if [ $os = macos ]; then
    for t in "${mac_targets[@]}"; do
      "${build[@]}" --release --locked ${jobs[@]+"${jobs[@]}"} --target "$t" -p gk-capi ${feats[@]+"${feats[@]}"}
    done
  else
    "${build[@]}" --release --locked ${jobs[@]+"${jobs[@]}"} -p gk-capi ${refs[@]+"${refs[@]}"} ${feats[@]+"${feats[@]}"}
  fi
  rm -rf "${out:?}/$dir"; mkdir -p "$out/$dir"
  # Record which GPUI engine produced this directory so tools/dist.sh can report it in VERSIONS.
  if [ "$dir" = ship ]; then echo "$engine" > "$out/$dir/ENGINE"; else echo gpui-fast > "$out/$dir/ENGINE"; fi
  case $os in
    linux) cp $rd/libgouikit.so "$out/$dir/"
      if [ "$shared_only" = 0 ]; then
        cp $rd/libgouikit.a "$out/$dir/libgouikit_static.a"
        # Strip residual LLVM bitcode sections (from prebuilt Rust std/core rlibs) so Go 1.27.4+
        # `#cgo LDFLAGS` archive validation accepts libgouikit_static.a cleanly.
        objcopy_bin=$(find_objcopy)
        "$objcopy_bin" --remove-section=.llvmbc --remove-section=.llvmcmd "$out/$dir/libgouikit_static.a"
      fi
      if [ ${#refs[@]} -gt 0 ]; then
        for f in $rd/ref-*; do case $f in *.d) ;; *) cp "$f" "$out/$dir/" ;; esac; done
      fi
      # Print the highest GLIBC_* symbol version referenced so CI/maintainers immediately see
      # if a build accidentally pulled in a newer host glibc symbol.
      echo "build-lib: newest glibc symbol: $(objdump -T "$out/$dir/libgouikit.so" | grep -o 'GLIBC_[0-9.]*' | sort -V | tail -1)" ;;
    macos)
      # Normalize each architecture slice's Mach-O install name to `@rpath/libgouikit.dylib`
      # (Cargo writes an absolute target path by default), ad-hoc re-sign each slice because
      # `install_name_tool` invalidates the arm64 linker signature, and join slices via `lipo`.
      sl=$out/$dir.slices; rm -rf "$sl"; mkdir -p "$sl"
      archs=()
      for t in "${mac_targets[@]}"; do
        case $t in aarch64-*) a=arm64 ;; x86_64-*) a=x86_64 ;; *) echo "build-lib.sh: no macOS architecture for $t" >&2; exit 2 ;; esac
        cp "target/$t/release/libgouikit.dylib" "$sl/$a.dylib"; archs+=("$a")
        if [ "$(otool -D "$sl/$a.dylib" | tail -1)" != "@rpath/libgouikit.dylib" ]; then
          install_name_tool -id @rpath/libgouikit.dylib "$sl/$a.dylib"
          codesign --force --sign - "$sl/$a.dylib"
        fi
      done
      f=$out/$dir/libgouikit.dylib
      lipo -create -output "$f" "$sl"/*.dylib
      if [ "$shared_only" = 0 ]; then
        objcopy_bin=$(find_objcopy)
        statics=()
        for t in "${mac_targets[@]}"; do
          case $t in aarch64-*) a=arm64 ;; x86_64-*) a=x86_64 ;; esac
          cp "target/$t/release/libgouikit.a" "$sl/$a.a"
          "$objcopy_bin" --remove-section=__LLVM,__bitcode --remove-section=__LLVM,__cmdline "$sl/$a.a"
          statics+=("$sl/$a.a")
        done
        lipo -create -output "$out/$dir/libgouikit_static.a" "${statics[@]}"
      fi
      rm -rf "$sl"
      lipo -info "$f"
      # Verify the resulting universal dylib contains the exact set of requested architecture slices.
      got=$(lipo -archs "$f" | awk '{for (i = 1; i <= NF; i++) print $i}' | sort | tr '\n' ' '); need=$(printf '%s\n' "${archs[@]}" | sort | tr '\n' ' ')
      [ "$got" = "$need" ] || { echo "build-lib.sh: $f has the slices $got, not $need" >&2; exit 1; }
      for a in "${archs[@]}"; do
        echo "build-lib: $a: install name $(otool -arch "$a" -D "$f" | tail -1), minimum macOS $(otool -arch "$a" -l "$f" | awk '/LC_BUILD_VERSION/{b=1} b&&/minos/&&!d{print $2; d=1}')"
      done ;;
    windows)
      # Ship two complementary Windows binaries:
      # 1. `gouikit.dll` (and `.dll.lib`) built with the default MSVC toolchain for purego dynamic loading.
      # 2. `libgouikit_static.a` built with the pinned GNU-ABI toolchain (`x86_64-pc-windows-gnu`)
      #    because Go cgo on Windows links via MinGW/lld rather than MSVC. Setting
      #    `RUSTC_BOOTSTRAP=1` + `-Zfunction-sections=yes` puts each function in its own COMDAT
      #    section so `--gc-sections` can dead-strip unused component families.
      # 3. `libgouikit_sys.a`: the `windows-targets` import library required by static links.
      cp $rd/gouikit.dll $rd/gouikit.dll.lib "$out/$dir/"
      if [ "$shared_only" = 0 ]; then
        gnu="$(sed -n 's/^channel = "\(.*\)"/\1/p' rust-toolchain.toml)-x86_64-pc-windows-gnu"
        RUSTC_BOOTSTRAP=1 RUSTFLAGS="${RUSTFLAGS:-} -Zfunction-sections=yes" \
          cargo "+$gnu" build --release --locked ${jobs[@]+"${jobs[@]}"} --target x86_64-pc-windows-gnu -p gk-capi ${feats[@]+"${feats[@]}"}
        cp target/x86_64-pc-windows-gnu/release/libgouikit.a "$out/$dir/libgouikit_static.a"
        # Strip LLVM bitcode and oversized -exclude-symbols .drectve sections so Go 1.27.4+
        # `#cgo LDFLAGS` archive validation accepts libgouikit_static.a cleanly.
        objcopy_bin=$(find_objcopy)
        "$objcopy_bin" --remove-section=.llvmbc --remove-section=.llvmcmd --remove-section=.drectve "$out/$dir/libgouikit_static.a"
        implib=$(find "${CARGO_HOME:-$HOME/.cargo}/registry/src" -path '*windows_x86_64_gnu-0.52*' -name libwindows.0.52.0.a | sort | tail -1)
        [ -n "$implib" ] || { echo "build-lib.sh: no libwindows.0.52.0.a under ${CARGO_HOME:-$HOME/.cargo}/registry/src" >&2; exit 1; }
        cp "$implib" "$out/$dir/libgouikit_sys.a"
      fi ;;
  esac
  echo "build-lib: $v built in $(( $(date +%s) - start )) s"; ls -l "$out/$dir"
done
if [ "${GK_LICENCES:-1}" = 1 ]; then
  # Collect third-party crate license notices matching the exact built target triple(s)
  # (on macOS, passes all universal slice triples so slice-specific crates are included).
  triple=$(rustc -vV | sed -n 's/^host: //p')
  [ $os != macos ] || triple="${mac_targets[*]}"
  rm -rf "${out:?}/licences"
  GK_LICENCE_TARGET=$triple "$py" tools/licences.py "$out/licences"
  echo "build-lib: licences for $triple in $out/licences"
fi
