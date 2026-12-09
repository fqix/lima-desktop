#!/bin/sh
# Installs Lima Desktop on macOS or Linux from the GitHub releases of fqix/lima-desktop.
#
#   curl -fsSL https://raw.githubusercontent.com/fqix/lima-desktop/main/scripts/install.sh | sh
#
# The script downloads the package for this platform, checks it against the SHA256SUMS file of
# the release and installs it:
#   macOS  the app is copied to /Applications as "Lima Desktop.app"
#   Linux  the .deb, .rpm or .pkg.tar.zst is installed with the system package manager (this
#          asks for sudo); without one of those, the AppImage is put into ~/.local/bin
#
# Environment variables:
#   LIMA_DESKTOP_VERSION   release to install, e.g. v0.1.0 (default: the latest release)
#   LIMA_DESKTOP_BASE_URL  what to download from in place of https://github.com, e.g. a mirror
#   LIMA_DESKTOP_FORMAT    Linux: deb, rpm, pkg or appimage (default: by the package manager found)
#   LIMA_DESKTOP_APP_DIR   macOS: directory to put the app into (default: /Applications)
#   LIMA_DESKTOP_BIN_DIR   Linux, AppImage only: directory to put it into (default: ~/.local/bin)
set -eu

REPO="fqix/lima-desktop"
APP_NAME="lima-desktop"
# The macOS app bundle. Up to version 0.2.0 it was called after the executable.
APP_BUNDLE="Lima Desktop.app"
OLD_APP_BUNDLE="$APP_NAME.app"
# Where the releases are: <GITHUB>/<REPO>/releases/...
GITHUB=${LIMA_DESKTOP_BASE_URL:-https://github.com}
GITHUB=${GITHUB%/}

say() {
  printf '%s\n' "$*"
}

fail() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need() {
  command -v "$1" > /dev/null 2>&1 || fail "$1 is required but was not found"
}

# Prints the release tag to install, e.g. v0.1.0.
resolve_tag() {
  if [ -n "${LIMA_DESKTOP_VERSION:-}" ]; then
    case "$LIMA_DESKTOP_VERSION" in
      v*) say "$LIMA_DESKTOP_VERSION" ;;
      *) say "v$LIMA_DESKTOP_VERSION" ;;
    esac
    return
  fi
  # /releases/latest redirects to /releases/tag/<tag>. Reading the redirect needs no API token
  # and is not subject to the API rate limit.
  url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$GITHUB/$REPO/releases/latest") ||
    fail "could not reach $GITHUB to find the latest release"
  tag=${url##*/}
  case "$tag" in
    v[0-9]*) say "$tag" ;;
    *) fail "could not determine the latest release (got $url); set LIMA_DESKTOP_VERSION" ;;
  esac
}

# Prints the SHA-256 checksum of a file.
sha256() {
  if command -v sha256sum > /dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum > /dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    fail "sha256sum or shasum is required to verify the download"
  fi
}

# download <file name> downloads a file of the release into $tmp.
download() {
  say "Downloading $1"
  curl -fL --retry 3 --progress-bar -o "$tmp/$1" "$base_url/$1" ||
    fail "could not download $base_url/$1"
}

# fetch <file name> downloads a package and checks it against SHA256SUMS.
fetch() {
  download "$1"
  want=$(awk -v name="$1" '$2 == name {print $1}' "$tmp/SHA256SUMS")
  [ -n "$want" ] || fail "SHA256SUMS of $tag does not list $1"
  got=$(sha256 "$tmp/$1")
  [ "$got" = "$want" ] || fail "checksum mismatch for $1: got $got, want $want"
  say "Checksum verified"
}

install_macos() {
  need hdiutil
  need ditto
  # Check the destination before downloading anything.
  dest_dir=${LIMA_DESKTOP_APP_DIR:-/Applications}
  if [ ! -d "$dest_dir" ]; then
    mkdir -p "$dest_dir" || fail "could not create $dest_dir"
  fi
  [ -w "$dest_dir" ] || fail "$dest_dir is not writable; set LIMA_DESKTOP_APP_DIR, for example to \$HOME/Applications"

  package="$APP_NAME-$version-macos-$arch.dmg"
  fetch "$package"

  mount_point="$tmp/mnt"
  mkdir "$mount_point"
  # Newer versions of macOS print a deprecation warning for hdiutil attach; it still works, and
  # its replacement does not exist on older versions.
  hdiutil attach -nobrowse -readonly -mountpoint "$mount_point" "$tmp/$package" > /dev/null 2>&1 ||
    fail "could not open $package"
  mounted=1
  # The app is installed under the name it has in the disk image, and a copy under the other
  # name is removed at the end: two apps with the same identifier next to each other would leave
  # it to chance which one opens.
  if [ -d "$mount_point/$APP_BUNDLE" ]; then
    bundle=$APP_BUNDLE
    other=$OLD_APP_BUNDLE
  elif [ -d "$mount_point/$OLD_APP_BUNDLE" ]; then
    bundle=$OLD_APP_BUNDLE
    other=$APP_BUNDLE
  else
    fail "$package does not contain $APP_BUNDLE"
  fi
  dest="$dest_dir/$bundle"

  # Copy next to the destination first and swap at the end, so that a failed copy does not
  # leave a half-installed app behind.
  staging="$dest_dir/.$bundle.installing"
  rm -rf "$staging"
  ditto "$mount_point/$bundle" "$staging" || fail "could not copy the app to $dest_dir"
  # The builds are signed ad hoc and not notarized, so a quarantined copy would be blocked on
  # first launch. curl normally does not set the attribute; clear it in case something did.
  xattr -dr com.apple.quarantine "$staging" 2> /dev/null || true
  # Move the old app aside rather than deleting it first: if the script is interrupted, either
  # the old or the new app is in place, and the old one is put back if the swap fails.
  old="$dest_dir/.$bundle.old"
  rm -rf "$old"
  if [ -e "$dest" ]; then
    say "Replacing the existing $dest"
    mv "$dest" "$old"
  fi
  if ! mv "$staging" "$dest"; then
    if [ -e "$old" ]; then
      mv "$old" "$dest"
    fi
    fail "could not move the app to $dest"
  fi
  rm -rf "$old"
  if [ -e "$dest_dir/$other" ]; then
    say "Removing $dest_dir/$other, which this copy replaces"
    # :? makes the command fail instead of removing the wrong thing if either part were empty.
    rm -rf "${dest_dir:?}/${other:?}"
  fi

  say ""
  say "Lima Desktop $version is installed in $dest"
  if pgrep -x "$APP_NAME" > /dev/null 2>&1; then
    say "It is currently running: quit and reopen it to use the new version."
  fi
  say "Open it from Launchpad, or run: open \"$dest\""
}

# as_root runs a command as root. When the script is piped into sh, sudo still asks for the
# password on the terminal.
as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  else
    sudo "$@"
  fi
}

# Prints the package format to install on this Linux system.
linux_format() {
  if [ -n "${LIMA_DESKTOP_FORMAT:-}" ]; then
    case "$LIMA_DESKTOP_FORMAT" in
      deb | rpm | pkg | appimage) say "$LIMA_DESKTOP_FORMAT" ;;
      *) fail "LIMA_DESKTOP_FORMAT must be deb, rpm, pkg or appimage, not '$LIMA_DESKTOP_FORMAT'" ;;
    esac
  elif command -v apt-get > /dev/null 2>&1; then
    say deb
  elif command -v dnf > /dev/null 2>&1 || command -v yum > /dev/null 2>&1 || command -v zypper > /dev/null 2>&1; then
    say rpm
  elif command -v pacman > /dev/null 2>&1; then
    say pkg
  else
    say appimage
  fi
}

install_linux() {
  format=$(linux_format)

  if [ "$format" = appimage ]; then
    package="$APP_NAME-$version-linux-$arch.AppImage"
    fetch "$package"
    bin_dir=${LIMA_DESKTOP_BIN_DIR:-$HOME/.local/bin}
    mkdir -p "$bin_dir" || fail "could not create $bin_dir"
    # Write next to the destination and rename, so that a running copy is replaced atomically.
    cp "$tmp/$package" "$bin_dir/.$APP_NAME.installing"
    chmod 755 "$bin_dir/.$APP_NAME.installing"
    mv "$bin_dir/.$APP_NAME.installing" "$bin_dir/$APP_NAME"
    say ""
    say "Lima Desktop $version is installed as $bin_dir/$APP_NAME"
    case ":$PATH:" in
      *":$bin_dir:"*) ;;
      *) say "$bin_dir is not in your PATH; run it with its full path or add the directory to PATH." ;;
    esac
    return
  fi

  # The package managers need root.
  if [ "$(id -u)" -ne 0 ]; then
    need sudo
  fi

  case "$format" in
    deb)
      need apt-get
      package="$APP_NAME-$version-linux-$arch.deb"
      fetch "$package"
      # apt-get (unlike dpkg -i) also installs the dependencies: GTK 4 and WebKitGTK 6.0.
      # The file has to be readable by the _apt user, which the private temporary directory is not.
      chmod 755 "$tmp"
      as_root apt-get install -y "$tmp/$package" || fail "apt-get could not install $package"
      ;;
    rpm)
      package="$APP_NAME-$version-linux-$arch.rpm"
      fetch "$package"
      if command -v dnf > /dev/null 2>&1; then
        as_root dnf install -y "$tmp/$package" || fail "dnf could not install $package"
      elif command -v yum > /dev/null 2>&1; then
        as_root yum install -y "$tmp/$package" || fail "yum could not install $package"
      elif command -v zypper > /dev/null 2>&1; then
        # The package is not signed.
        as_root zypper --non-interactive install --allow-unsigned-rpm "$tmp/$package" ||
          fail "zypper could not install $package"
      else
        fail "no dnf, yum or zypper found to install $package"
      fi
      ;;
    pkg)
      need pacman
      package="$APP_NAME-$version-linux-$arch.pkg.tar.zst"
      fetch "$package"
      as_root pacman -U --noconfirm "$tmp/$package" || fail "pacman could not install $package"
      ;;
  esac

  say ""
  say "Lima Desktop $version is installed. Start it from the application menu, or run: $APP_NAME"
}

cleanup() {
  if [ "${mounted:-0}" = 1 ]; then
    hdiutil detach "$tmp/mnt" > /dev/null 2>&1 || true
  fi
  if [ -n "${tmp:-}" ]; then
    rm -rf "$tmp"
  fi
}

# Everything runs from a function that is called on the last line, so that a download of this
# script that was cut short does nothing instead of running half of it.
main() {
  need curl
  need awk

  os=$(uname -s)
  machine=$(uname -m)
  case "$machine" in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) fail "unsupported architecture: $machine" ;;
  esac
  # A shell running under Rosetta reports x86_64 on Apple silicon.
  if [ "$os" = Darwin ] && [ "$(sysctl -n sysctl.proc_translated 2> /dev/null || true)" = 1 ]; then
    arch=arm64
  fi

  tag=$(resolve_tag)
  version=${tag#v}
  base_url="$GITHUB/$REPO/releases/download/$tag"

  tmp=$(mktemp -d)
  mounted=0
  trap cleanup EXIT
  trap 'exit 1' INT TERM

  say "Installing Lima Desktop $version ($os, $arch)"
  download SHA256SUMS

  case "$os" in
    Darwin) install_macos ;;
    Linux) install_linux ;;
    *) fail "unsupported operating system: $os (on Windows, use install.ps1)" ;;
  esac
}

main "$@"
