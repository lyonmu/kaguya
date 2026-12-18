#!/usr/bin/env bash
# 由 package-deb.sh 加载。使用独立的 apt 状态，只解包目标库，不启用主机 multiarch。
prepare_sysroot() (
  set -euo pipefail
  local mirror work suite
  case "$arch" in
    arm64) mirror=https://ports.ubuntu.com/ubuntu-ports ;;
    amd64) mirror=https://archive.ubuntu.com/ubuntu ;;
  esac
  mkdir -p "$build_dir"
  work=$(mktemp -d "$build_dir/.apt.XXXXXXXX")
  trap 'rm -rf -- "$work"' EXIT
  cd "$work"
  mkdir -p empty lists/partial archives/partial root
  touch status
  export APT_CONFIG="$work/apt.conf"
  cat >apt.conf <<CONF
Dir::Etc::parts "$work/empty";
Dir::Etc::sourcelist "$work/sources.list";
Dir::Etc::sourceparts "$work/empty";
Dir::State "$work";
Dir::State::status "$work/status";
Dir::Cache "$work";
Dir::Log "$work";
APT::Architecture "$arch";
APT::Architectures { "$arch"; };
Acquire::Languages "none";
CONF
  for suite in noble noble-updates noble-security; do
    echo "deb [arch=$arch signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] $mirror $suite main universe" >> sources.list
  done
  apt-get update --error-on=any
  apt-get --download-only --no-install-recommends -y install \
    libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libssl-dev libgcc-13-dev
  unpack_sysroot
  mv -T root "$sysroot"
)

unpack_sysroot() {
  local package metadata
  mkdir -p control
  for package in archives/*.deb; do
    dpkg-deb --fsys-tarfile "$package" | tar -xf - -C root --no-same-owner --no-same-permissions \
      --transform='flags=r;s,^\./lib,./usr/lib,' --exclude='./usr/bin' --exclude='./usr/sbin' --exclude='./etc' --exclude='./var'
    metadata="control/${package##*/}"
    dpkg-deb -e "$package" "$metadata"
    if [[ -f "$metadata/shlibs" ]]; then cat "$metadata/shlibs"; fi
  done >root/shlibs
  ln -s usr/lib root/lib
  if [[ "$arch" == amd64 ]]; then ln -s usr/lib64 root/lib64; fi
}

# 只需用户态模拟器，无需注册 binfmt 或执行安装脚本。
deb_qemu() (
  set -euo pipefail
  local name="qemu-$1-static" dir=$2 work
  if command -v "$name"; then return; fi
  if [[ ! -x "$dir/$name" ]]; then
    [[ "${3:-}" == build ]] || { echo "missing $name" >&2; exit 1; }
    mkdir -p "$dir"
    work=$(mktemp -d "$dir/.qemu.XXXXXXXX")
    trap 'rm -rf -- "$work"' EXIT
    cd "$work"
    apt-get download qemu-user-static >&2
    dpkg-deb --fsys-tarfile qemu-user-static_*.deb | tar -xf - --no-same-owner "./usr/bin/$name"
    mv -T "usr/bin/$name" "$dir/$name"
  fi
  printf '%s\n' "$dir/$name"
)

setup_cross() {
  local tool emulator
  build_dir="$root/target/deb-$arch"
  sysroot="$build_dir/sysroot"
  [[ ! -L "$build_dir" && ! -L "$sysroot" ]] || fail 'unexpected symbolic link in cross build directory'
  [[ -z "${OPENSSL_STATIC_LIB:-}" ]] || fail 'cross builds require the target Ubuntu libcrypto.a'
  for tool in clang ld.lld llvm-ar llvm-ranlib apt-get; do
    command -v "$tool" >/dev/null || fail "cross build requires $tool"
  done
  emulator=$(deb_qemu "$cpu" "$build_dir" "$1")
  if [[ ! -d "$sysroot" ]]; then
    [[ "$1" == build ]] || fail "missing target libraries, run make deb GOARCH=$arch"
    prepare_sysroot
  fi
  export KAGUYA_CROSS_DIR="$build_dir"
  export KAGUYA_CROSS_HOST="$cpu-linux-gnu"
  export CC="clang --target=$KAGUYA_CROSS_HOST --sysroot=$sysroot -fuse-ld=lld -Wno-unused-command-line-argument"
  export AR=llvm-ar RANLIB=llvm-ranlib
  export CGO_LDFLAGS="${CGO_LDFLAGS:-} -Wl,--as-needed"
  export PKG_CONFIG_PATH= PKG_CONFIG_SYSROOT_DIR="$sysroot"
  # Clang 已在 sysroot 搜索该目录。避免 cgo 将其中的 libc.so 链接脚本当作 ELF 校验。
  export PKG_CONFIG_SYSTEM_LIBRARY_PATH="$sysroot/usr/lib/$KAGUYA_CROSS_HOST"
  export PKG_CONFIG_LIBDIR="$sysroot/usr/lib/$KAGUYA_CROSS_HOST/pkgconfig:$sysroot/usr/share/pkgconfig"
  runner=("$emulator" -L "$sysroot")
  # 用目标包自带的 shlibs 生成依赖，避免从主机的 dpkg 数据库推断版本。
  shlib_args=("-l$sysroot/usr/lib/$KAGUYA_CROSS_HOST" "-L$sysroot/shlibs")
}
