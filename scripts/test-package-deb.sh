#!/usr/bin/env bash
# 在 make deb 后执行；只解包和模拟安装，不写入真实用户目录。
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")/.."
source scripts/package-arch.sh
if [[ -z "${GOARCH:-}" ]]; then
  GOARCH=amd64 bash scripts/test-package-deb.sh
  GOARCH=arm64 bash scripts/test-package-deb.sh
  exit 0
fi
version=$(cat VERSION)
revision=${DEB_REVISION:-1}
case "$GOARCH" in
  amd64) suffix=X86_64; machine=X86-64; cpu=x86_64 ;;
  arm64) suffix=aarch64; machine=AArch64; cpu=aarch64 ;;
  *) exit 1 ;;
esac
[[ "$(package_arch "$GOARCH")" == "$suffix" ]]
pkg="./target/Kaguya-${version}-${suffix}.deb"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
sha256sum "$pkg" >"$work/checksum"
[[ "$(dpkg-deb -f "$pkg" Package)" == kaguya ]]
[[ "$(dpkg-deb -f "$pkg" Version)" == "$version-$revision" ]]
[[ "$(dpkg-deb -f "$pkg" Architecture)" == "$GOARCH" ]]
dpkg-deb -I "$pkg"
dpkg-deb -c "$pkg"
dpkg-deb -x "$pkg" "$work/out"
bin=$work/out/usr/bin/kaguya
readelf -h "$bin" >"$work/elf"
grep -q "Machine:.*$machine" "$work/elf"
go version -m "$bin" | grep -Fx $'\tbuild\tGOARCH='"$GOARCH"
if [[ "$GOARCH" != "$(dpkg --print-architecture)" ]]; then
  dir="$PWD/target/deb-$GOARCH"
  cmp "$dir/kaguya" "$bin"
  source scripts/deb-cross.sh
  emulator=$(deb_qemu "$cpu" "$dir")
  "$emulator" -L "$dir/sysroot" "$bin" --version | grep -Fx $'program version:\t'"$version"
else
  cmp target/kaguya "$bin"
fi
desktop-file-validate "$work/out/usr/share/applications/com.lyonmu.kaguya.desktop"
for size in 48 128 256 512; do
  dim=${size}x$size
  icon=$work/out/usr/share/icons/hicolor/$dim/apps/com.lyonmu.kaguya.png
  [[ "$(identify -format '%wx%h %[channels]' "$icon")" == "$dim srgba" ]]
done
readelf -d "$bin" >"$work/dynamic"
# apt 安装模拟和无显示器启动检查必须使用主机架构。
if [[ "$GOARCH" != "$(dpkg --print-architecture)" ]]; then exit 0; fi
ldd "$bin" >"$work/ldd"
if grep 'not found' "$work/ldd"; then exit 1; fi
apt-get -s install "$pkg"

(
  unset DISPLAY WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS DB_PATH DB_KEY_FILE KAGUYA_SECRET_KEY
  export HOME=$work/home KAGUYA_WEB_CHANNELS=invalid
  mkdir "$HOME"
  "$bin" --version
  "$bin" --help >"$work/help" 2>&1
  if grep -E -- '--(web|web-channels|host|port|trusted-host)([ =,]|$)' "$work/help"; then exit 1; fi
  for flag in --web --web-channels --host=127.0.0.1 --port=9024 -p9024 --trusted-host=localhost; do
    if "$bin" "$flag" >"$work/cli" 2>&1; then exit 1; fi
    grep -i 'unknown flag' "$work/cli"
  done
  if "$bin" --router-prefix=/custom/v1 >"$work/cli" 2>&1; then exit 1; fi
  grep -F 'DISPLAY' "$work/cli" || grep -F 'Wayland' "$work/cli"
  [[ ! -e "$HOME/.kaguya" ]]
)

# 每个负例都必须停在预检或输入校验，不能改变已生成的包。
reject() {
  if "$@" >"$work/rejected" 2>&1; then
    echo "expected rejection: $*" >&2
    exit 1
  fi
  sha256sum --check "$work/checksum"
}
reject make deb CGO_ENABLED=0
reject make deb GOARCH=386
reject make deb GOOS=darwin
reject make deb DEB_REVISION=bad
reject make deb PRODUCTION_TAG=server
reject env CGO_ENABLED=1 PKG_CONFIG_LIBDIR="$work" PKG_CONFIG_PATH= bash scripts/package-deb.sh check
ln -s "$PWD/target/kaguya" "$work/link"
reject env CGO_ENABLED=1 bash scripts/package-deb.sh package "$work/link"
mkdir -p "$work/openssl/lib" "$work/openssl/include/openssl"
cp "$(pkg-config --variable=includedir libcrypto)/openssl/opensslv.h" "$work/openssl/include/openssl/"
cp /usr/share/common-licenses/Apache-2.0 "$work/openssl/LICENSE"
printf 'invalid archive' >"$work/openssl/lib/libcrypto.a"
reject env CGO_ENABLED=1 OPENSSL_STATIC_LIB="$work/openssl/lib/libcrypto.a" bash scripts/package-deb.sh check

# 在副本中制造缺失嵌入资源和版本格式错误，不改动原检出。
mkdir "$work/source"
cp --parents VERSION go.mod web/bun.lock images/kaguya.png build/linux/* LICENSE \
  scripts/package-deb.sh scripts/package-arch.sh target/kaguya target/sqlcipher/lib/libsqlite3.a "$work/source"
fixture=(env CGO_ENABLED=1 GIT_DIR="$(git rev-parse --absolute-git-dir)" bash "$work/source/scripts/package-deb.sh")
reject "${fixture[@]}" package ./target/kaguya
grep -F 'internal/api/v1/system/frontend/index.html' "$work/rejected"
echo invalid >"$work/source/VERSION"
reject "${fixture[@]}" check
grep -F 'invalid VERSION' "$work/rejected"
