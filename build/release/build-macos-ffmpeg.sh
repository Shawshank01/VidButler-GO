#!/usr/bin/env bash
# Adapted from VidButler's Electron release builder (cdcfa93).
set -euo pipefail

case "$1" in
    darwin-amd64) arch=x86_64; configure_arch=x86_64 ;;
    darwin-arm64) arch=arm64; configure_arch=aarch64 ;;
    *) echo "Unsupported macOS target: $1" >&2; exit 1 ;;
esac

scratch="$2"
output="$3"
sources="$scratch/sources"
work="$scratch/build"
prefix="$scratch/static"
mkdir -p "$work" "$prefix"
node build/release/media-tools.mjs mac-sources "$sources"

export CC=clang CXX=clang++ MACOSX_DEPLOYMENT_TARGET=13.0
export CFLAGS="-arch $arch -I$prefix/include"
export CXXFLAGS="$CFLAGS -stdlib=libc++"
export LDFLAGS="-arch $arch -L$prefix/lib"
export PKG_CONFIG_LIBDIR="$prefix/lib/pkgconfig:$prefix/share/pkgconfig"
export PKG_CONFIG_PATH="$PKG_CONFIG_LIBDIR"
export PKG_CONFIG_SYSROOT_DIR=
jobs="$(sysctl -n hw.ncpu)"

build_cmake() {
    local name="$1" source="$2"
    shift 2
    cmake -S "$source" -B "$work/$name" -G Ninja \
        -DCMAKE_OSX_ARCHITECTURES="$arch" -DCMAKE_OSX_DEPLOYMENT_TARGET=13.0 \
        -DCMAKE_INSTALL_PREFIX="$prefix" -DCMAKE_BUILD_TYPE=Release \
        -DBUILD_SHARED_LIBS=OFF "$@"
    cmake --build "$work/$name"
    cmake --install "$work/$name"
}

build_meson() {
    local name="$1"
    shift
    meson setup "$work/$name" "$sources/$name" \
        --prefix "$prefix" --libdir lib --buildtype release --default-library static "$@"
    meson compile -C "$work/$name"
    meson install -C "$work/$name"
}

build_autoconf() (
    name="$1"
    shift
    cd "$sources/$name"
    ./configure --prefix="$prefix" --enable-static --disable-shared "$@"
    make -j"$jobs"
    make install
)

build_cmake freetype "$sources/freetype" \
    -DFT_DISABLE_ZLIB=TRUE -DFT_DISABLE_BZIP2=TRUE -DFT_DISABLE_PNG=TRUE \
    -DFT_DISABLE_BROTLI=TRUE -DFT_DISABLE_HARFBUZZ=TRUE -DFT_DISABLE_HVF=TRUE
build_meson dav1d -Denable_tools=false -Denable_tests=false
build_meson fribidi -Dtests=false -Ddocs=false
build_meson harfbuzz -Dfreetype=disabled -Dglib=disabled -Dgobject=disabled \
    -Dcairo=disabled -Dicu=disabled -Dtests=disabled -Ddocs=disabled -Dutilities=disabled \
    -Dsubset=disabled -Draster=disabled -Dvector=disabled -Dgpu=disabled
# FFmpeg and libass link the static C++ HarfBuzz archive from C.
if grep -q '^Libs.private:' "$prefix/lib/pkgconfig/harfbuzz.pc"; then
    sed -i.bak 's/^Libs.private:.*$/& -lc++/' "$prefix/lib/pkgconfig/harfbuzz.pc"
else
    echo 'Libs.private: -lc++' >> "$prefix/lib/pkgconfig/harfbuzz.pc"
fi
build_autoconf libass --disable-fontconfig --disable-require-system-font-provider --disable-asm
build_autoconf lame --disable-frontend --disable-decoder
build_autoconf opus --disable-extra-programs
build_cmake x265 "$sources/x265/source" -DENABLE_SHARED=OFF -DENABLE_CLI=OFF -DCMAKE_POLICY_VERSION_MINIMUM=3.5
sed -i.bak 's/-lstdc++/-lc++/g' "$prefix/lib/pkgconfig/x265.pc"
(
    cd "$sources/x264"
    ./configure --host="$configure_arch-apple-darwin" --prefix="$prefix" \
        --enable-static --enable-pic --disable-cli --disable-opencl
    make -j"$jobs"
    make install
)

(
    cd "$sources/ffmpeg"
    ./configure --prefix="$output" --arch="$configure_arch" --cc=clang \
        --disable-autodetect --enable-gpl --enable-static --disable-shared --disable-debug --disable-doc \
        --enable-libass --enable-libdav1d --disable-decoder=av1 --enable-libx264 --enable-libx265 \
        --enable-libmp3lame --enable-libopus --enable-zlib --enable-videotoolbox --enable-audiotoolbox --enable-securetransport \
        --pkg-config-flags=--static --extra-cflags="$CFLAGS" --extra-ldflags="$LDFLAGS" \
        --extra-libs='-lc++ -framework CoreFoundation -framework CoreText -framework CoreGraphics -framework CoreMedia -framework CoreVideo -framework VideoToolbox -framework AudioToolbox'
    make -j"$jobs" ffmpeg ffprobe
    install -m 755 ffmpeg ffprobe "$output"
    cp COPYING.GPLv2 "$output/FFmpeg-LICENSE.txt"
)

# A release must run without Homebrew or MacPorts libraries on the user's Mac.
for tool in ffmpeg ffprobe; do
    otool -L "$output/$tool" | tail -n +2 | awk '
        $1 !~ /^\/usr\/lib\// && $1 !~ /^\/System\/Library\// { print; bad=1 }
        END { exit bad }
    '
done
