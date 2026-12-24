#!/usr/bin/env bash
# Native Linux and MSYS2 builds use the release archive verified by media-tools.mjs.
set -euo pipefail

target="$1"
source_dir="$2"
output="$3"
case "$target" in
    linux-*)
        flags=(--enable-version3 --enable-openssl)
        suffix=
        ;;
    windows-*)
        source_dir="$(cygpath -u "$source_dir")"
        output="$(cygpath -u "$output")"
        case "$target:$MSYSTEM" in
            windows-amd64:CLANG64) arch=x86_64 ;;
            windows-arm64:CLANGARM64) arch=aarch64 ;;
            *) echo "Unexpected MSYS2 environment $MSYSTEM for $target" >&2; exit 1 ;;
        esac
        flags=(--toolchain=llvm --target-os=mingw32 --arch="$arch" --enable-schannel)
        suffix=.exe
        ;;
    *) exit 1 ;;
esac
cd "$source_dir"
./configure --disable-autodetect --disable-shared --enable-static --disable-debug --disable-doc \
    --enable-gpl --enable-libass --enable-libdav1d --disable-decoder=av1 --enable-libx264 \
    --enable-libx265 --enable-libmp3lame --enable-libopus --enable-libvorbis --enable-libvpx \
    --enable-zlib "${flags[@]}"
make -j"$(nproc)" "ffmpeg$suffix" "ffprobe$suffix"
install -m 755 "ffmpeg$suffix" "ffprobe$suffix" "$output"

if [[ $target == linux-* ]]; then
    cp COPYING.GPLv3 "$output/FFmpeg-LICENSE.txt"
    # ldd includes transitive dependencies. Leave the dynamic loader and glibc to the host.
    ldd ffmpeg ffprobe | awk '$2 == "=>" && $3 ~ /^\// {print $3}' | sort -u |
    while read -r lib; do
        case "${lib##*/}" in
            libc.so.*|libm.so.*|libdl.so.*|libpthread.so.*|librt.so.*|libresolv.so.*|libutil.so.*) continue ;;
        esac
        cp -L "$lib" "$output/"
    done
    patchelf --force-rpath --set-rpath '$ORIGIN' "$output/ffmpeg" "$output/ffprobe"
else
    cp COPYING.GPLv2 "$output/FFmpeg-LICENSE.txt"
    # Follow MinGW imports recursively, leaving Windows system DLLs to the OS.
    copy_imports() {
        local file="$1" dll
        llvm-objdump -p "$file" | awk '/DLL Name:/ {sub(/\r$/, ""); print $3}' |
        while read -r dll; do
            if [[ -f "$MINGW_PREFIX/bin/$dll" && ! -f "$output/$dll" ]]; then
                cp "$MINGW_PREFIX/bin/$dll" "$output/"
                copy_imports "$output/$dll"
            fi
        done
    }
    copy_imports "$output/ffmpeg.exe"
    copy_imports "$output/ffprobe.exe"
fi
