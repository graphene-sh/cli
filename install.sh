#!/usr/bin/env sh
set -eu

REPO="graphene-sh/cli"
BINARY="graphene"

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"

case "$arch" in
  x86_64|amd64) arch="amd64" ;;
  arm64|aarch64) arch="arm64" ;;
  *)
    echo "unsupported architecture: $arch" >&2
    exit 1
    ;;
esac

case "$os" in
  darwin|linux) ext="tar.gz" ;;
  *)
    echo "unsupported operating system: $os" >&2
    exit 1
    ;;
esac

latest_tag="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": "\([^"]*\)".*/\1/p' | head -n1)"
if [ -z "$latest_tag" ]; then
  echo "failed to resolve latest release tag" >&2
  exit 1
fi

archive="${BINARY}_${latest_tag}_${os}_${arch}.${ext}"
url="https://github.com/${REPO}/releases/download/${latest_tag}/${archive}"
checksum_url="https://github.com/${REPO}/releases/download/${latest_tag}/checksums.txt"

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT INT TERM

curl -fsSL "$url" -o "$tmpdir/$archive"
curl -fsSL "$checksum_url" -o "$tmpdir/checksums.txt"

expected="$(grep "  $archive$" "$tmpdir/checksums.txt" | awk '{print $1}')"
if [ -z "$expected" ]; then
  echo "checksum entry missing for $archive" >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "$tmpdir/$archive" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  actual="$(shasum -a 256 "$tmpdir/$archive" | awk '{print $1}')"
else
  echo "sha256sum/shasum not found" >&2
  exit 1
fi

if [ "$actual" != "$expected" ]; then
  echo "checksum verification failed for $archive" >&2
  exit 1
fi

mkdir -p "$tmpdir/unpack"
tar -xzf "$tmpdir/$archive" -C "$tmpdir/unpack"

install_path="/usr/local/bin/$BINARY"
if [ ! -w /usr/local/bin ]; then
  echo "installing with sudo to $install_path"
  sudo install -m 0755 "$tmpdir/unpack/$BINARY" "$install_path"
else
  install -m 0755 "$tmpdir/unpack/$BINARY" "$install_path"
fi

echo "installed $BINARY to $install_path"
