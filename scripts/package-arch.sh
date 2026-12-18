# Go、Debian 和 Mach-O 使用各自的架构名，发行文件统一使用以下后缀。
package_arch() {
  case "$1" in
    amd64|x86_64) printf 'X86_64' ;;
    arm64) printf 'aarch64' ;;
    *) echo "unsupported package architecture: $1" >&2; return 1 ;;
  esac
}

dmg_path() {
  local arch
  arch=$(package_arch "$(lipo -archs "$1/Contents/MacOS/kaguya")") || return 1
  printf '%s/Kaguya-%s-%s.dmg' "$(dirname "$1")" "$2" "$arch"
}
