#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C
umask 022
root=$(cd "$(dirname "$0")/.." && pwd -P)
cd "$root"

fail() { printf 'kaguya deb: %s\n' "$*" >&2; exit 1; }
regular() { [[ -f "$1" && -r "$1" && ! -L "$1" && -s "$1" ]] || fail "expected readable regular file: $1"; }

app_id=com.lyonmu.kaguya
desktop=build/linux/$app_id.desktop
sizes=(48 128 256 512)
check() {
  local tool file missing=() host_arch crypto_prefix go_flags
  for tool in go bun git cc make curl tar openssl tclsh ar pkg-config convert readelf ldd \
    dpkg dpkg-deb dpkg-shlibdeps desktop-file-validate sha256sum; do
    command -v "$tool" >/dev/null || missing+=("$tool")
  done
  ((${#missing[@]} == 0)) || fail "missing tools: ${missing[*]}"
  # shellcheck source=/dev/null
  source /etc/os-release
  [[ ! -L target ]] || fail "target must not be a symbolic link"
  [[ "$ID" == ubuntu && "$VERSION_ID" == 24.04 && "$VERSION_CODENAME" == noble ]] || fail 'requires Ubuntu 24.04 (noble)'
  host_arch=$(dpkg --print-architecture)
  [[ "$host_arch" == amd64 && "$(go env GOHOSTOS)" == linux && "$(go env GOHOSTARCH)" == amd64 ]] || fail 'requires native Linux amd64'
  [[ "$(go env GOOS)" == linux && "$(go env GOARCH)" == amd64 && "$(go env CGO_ENABLED)" == 1 ]] || fail 'requires GOOS=linux GOARCH=amd64 CGO_ENABLED=1'
  go_flags=$(go env GOFLAGS)
  [[ "${PRODUCTION_TAG:-production}" == production && ! "$go_flags" =~ (^|[[:space:]])-+tags(=|[[:space:]]) ]] || fail 'use only the production build tag'
  for file in VERSION go.mod web/bun.lock images/kaguya.png "$desktop" build/linux/control LICENSE; do regular "$file"; done
  [[ "$(go env GOVERSION)" == "go$(awk '$1=="go" {print $2}' go.mod)" ]] || fail 'Go version does not match go.mod'
  bun --version >/dev/null
  commit=$(git rev-parse --verify HEAD)
  upstream=$(cat VERSION)
  revision=${DEB_REVISION-1}
  [[ "$upstream" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && "$revision" =~ ^[1-9][0-9]*$ ]] || fail 'invalid VERSION or DEB_REVISION'
  version=$upstream-$revision
  dpkg --validate-version "$version"
  desktop-file-validate "$desktop"

  pkg-config --print-errors --exists gtk4 webkitgtk-6.0 libsoup-3.0 gio-unix-2.0 glib-2.0 gobject-2.0 x11 libcrypto
  crypto=${OPENSSL_STATIC_LIB:-$(pkg-config --variable=libdir libcrypto)/libcrypto.a}
  if [[ -z "${OPENSSL_STATIC_LIB:-}" ]]; then
    [[ ! -e target/openssl ]] || fail 'unexpected target/openssl in Linux build'
    regular "$(pkg-config --variable=includedir libcrypto)/openssl/opensslv.h"
    crypto_license=/usr/share/doc/libssl3t64/copyright
  else
    [[ "$crypto" == /*/libcrypto.a ]] || fail 'OPENSSL_STATIC_LIB requires an absolute path ending in libcrypto.a'
    crypto_prefix=$(cd "$(dirname "$crypto")/.." && pwd -P)
    regular "$crypto_prefix/include/openssl/opensslv.h"
    crypto_license="$crypto_prefix/LICENSE.txt"
    if [[ ! -f "$crypto_license" ]]; then crypto_license="$crypto_prefix/LICENSE"; fi
  fi
  regular "$crypto"
  regular "$crypto_license"
  regular /usr/share/common-licenses/Apache-2.0
  readelf -h "$crypto" | awk '/Machine:/ { if ($0 !~ /X86-64/) bad=1; seen=1 } END { exit bad || !seen }' || fail 'invalid amd64 OpenSSL archive'
}

verify_binary() {
  local bin=$1 meta version_info fingerprint
  regular "$bin"
  [[ -x "$bin" && "$bin" -ef target/kaguya ]] || fail 'expected executable target/kaguya'
  regular target/kaguya
  regular target/sqlcipher/lib/libsqlite3.a
  regular internal/api/v1/system/frontend/index.html
  regular web/dist/index.html
  cmp web/dist/index.html internal/api/v1/system/frontend/index.html || fail 'stale embedded frontend'
  regular web/dist/.vite/license.md
  regular target/sqlcipher/SQLCipher-LICENSE.md
  readelf -h "$bin" >"$work/elf"
  grep -q 'Machine:.*X86-64' "$work/elf" || fail 'not an amd64 ELF'
  meta=$(go version -m "$bin")
  for item in GOOS=linux GOARCH=amd64 CGO_ENABLED=1 -tags=production; do
    grep -Fxq -- $'\tbuild\t'"$item" <<<"$meta" || fail "unexpected build settings: $item"
  done
  grep -Fq $'\tdep\tgithub.com/wailsapp/wails/v3\t' <<<"$meta" || fail 'missing Wails dependency'
  grep -Fq -- '-DUSE_LIBSQLITE3' <<<"$meta" || fail 'SQLCipher build flag missing'
  grep -Fq -- "$root/target/sqlcipher/lib/libsqlite3.a $crypto " <<<"$meta" || fail 'incorrect SQLCipher or OpenSSL archive'
  fingerprint=$(cksum target/sqlcipher/lib/libsqlite3.a "$crypto" | awk '{printf "%s_%s_", $1, $2}')
  grep -Fq -- "-DKAGUYA_STATIC_ARCHIVES=$fingerprint" <<<"$meta" || fail 'archive fingerprint does not match binary'
  readelf -d "$bin" >"$work/dynamic"
  for lib in libgtk-4.so libwebkitgtk-6.0.so; do
    grep -Fq "[$lib." "$work/dynamic" || fail "missing $lib"
  done
  if grep -Eq 'NEEDED.*\[lib(sqlite3|crypto|ssl)\.' "$work/dynamic"; then fail 'unexpected dynamic database or crypto linkage'; fi
  readelf --dyn-syms -W "$bin" >"$work/symbols"
  if grep -Eq '[[:space:]]sqlite3_[[:alnum:]_]+$' "$work/symbols"; then fail 'SQLCipher symbols exposed to WebKit'; fi
  ldd "$bin" >"$work/ldd"
  if grep -Fq 'not found' "$work/ldd"; then fail 'unresolved shared libraries'; fi
  version_info=$("$bin" --version)
  grep -Fq "commit: $commit)" <<<"$version_info" || fail 'binary does not match HEAD'
  grep -Fxq $'program version:\t'"$upstream" <<<"$version_info" || fail 'binary does not match VERSION'
}

# Go 只收集生产依赖所属模块根目录的许可证，前端由 Vite 按实际打包内容生成。
notices() {
  local dir module notice
  cat LICENSE target/sqlcipher/SQLCipher-LICENSE.md "$crypto_license" /usr/share/common-licenses/Apache-2.0 \
    "$(go env GOROOT)/LICENSE" web/src/components/liquid-glass/LICENSE web/dist/.vite/license.md
  go list -mod=readonly -tags production -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' . | sort -u >"$work/modules"
  shopt -s nullglob nocaseglob
  while IFS=$'\t' read -r module dir; do
    [[ -n "$module" ]] || continue
    printf '\n\n%s\n' "$module"
    local found=false
    for notice in "$dir"/{license,licence,copying,notice}*; do
      [[ -f "$notice" && ! -L "$notice" ]] || continue
      cat "$notice"
      found=true
    done
    "$found" || fail "missing license for $module"
  done <"$work/modules"
}

dependencies() {
  local result shared dep
  result=$(cd "$work" && dpkg-shlibdeps -O -e"$stage/usr/bin/kaguya") || fail 'dpkg-shlibdeps failed'
  [[ "$result" == shlibs:Depends=?* && "$result" != *$'\n'* ]] || fail 'cannot resolve runtime dependencies'
  shared=${result#shlibs:Depends=}
  [[ "$shared" == *libgtk-4-* && "$shared" == *libwebkitgtk-6.0-* ]] || fail 'missing GUI dependencies'
  for dep in bash git ripgrep fd-find ca-certificates xdg-utils dbus-user-session; do
    if [[ ! ", $shared," =~ ,[[:space:]]*$dep([[:space:]]|,) ]]; then shared+=", $dep"; fi
  done
  printf '%s' "$shared"
}

case "${1:-}" in
  check) [[ $# == 1 ]] || fail 'usage: package-deb.sh check'; check; exit 0 ;;
  package) [[ $# == 2 ]] || fail 'usage: package-deb.sh package ./target/kaguya' ;;
  *) fail 'usage: package-deb.sh check | package ./target/kaguya' ;;
esac
check
[[ -d target && ! -L target ]] || fail 'expected a local target directory'
work=$(mktemp -d "$root/target/deb.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
stage=$work/debian/kaguya
archive=$work/kaguya.deb
# 文件名与 macOS DMG 对齐，Debian 修订号仅用于包内版本比较。
out="$root/target/Kaguya-${upstream}.deb"
verify_binary "$2"

install -Dm0644 build/linux/control "$work/debian/control"
install -Dm0755 "$2" "$stage/usr/bin/kaguya"
install -Dm0644 "$desktop" "$stage/usr/share/applications/$app_id.desktop"
for size in "${sizes[@]}"; do
  dim=${size}x${size}
  convert images/kaguya.png -resize "$dim" -gravity center -background none -extent "$dim" -strip "PNG32:$work/icon.png"
  install -Dm0644 "$work/icon.png" "$stage/usr/share/icons/hicolor/$dim/apps/$app_id.png"
done
notices >"$work/copyright"
install -Dm0644 "$work/copyright" "$stage/usr/share/doc/kaguya/copyright"
install -d -m0755 "$stage/DEBIAN"
depends=$(dependencies)
installed_size=$(du -sk --apparent-size "$stage/usr" | cut -f1)
{
  sed -n '/^Package:/,$p' build/linux/control
  printf 'Version: %s\nSection: utils\nPriority: optional\n' "$version"
  sed -n '/^Maintainer:/p' build/linux/control
  printf 'Depends: %s\nInstalled-Size: %s\n' "$depends" "$installed_size"
} >"$stage/DEBIAN/control"

dpkg-deb --root-owner-group --build "$stage" "$archive" >/dev/null
dpkg-deb -I "$archive" >/dev/null
dpkg-deb -c "$archive" >"$work/contents"
awk '
  $2 != "root/root" {exit 1}
  $1 == "drwxr-xr-x" {next}
  $6 == "./usr/bin/kaguya" && $1 == "-rwxr-xr-x" {bin++; next}
  $1 != "-rw-r--r--" {exit 1}
  $6 == "./usr/share/doc/kaguya/copyright" {doc++; next}
  $6 == "./usr/share/applications/com.lyonmu.kaguya.desktop" {desktop++; next}
  $6 ~ /^\.\/usr\/share\/icons\/hicolor\/(48x48|128x128|256x256|512x512)\/apps\/com\.lyonmu\.kaguya\.png$/ {icons++; next}
  {exit 1}
  END {if (bin!=1 || doc!=1 || desktop!=1 || icons!=4) exit 1}
' "$work/contents" || fail 'unexpected package files, owner or permissions'
[[ "$(dpkg-deb -f "$archive" Version)" == "$version" ]] || fail 'incorrect package version'
digest=$(sha256sum "$archive")
mv -fT -- "$archive" "$out"
printf '%s  %s\n' "${digest%% *}" "$out"
