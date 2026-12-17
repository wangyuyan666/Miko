#!/usr/bin/env bash
set -euo pipefail

REPO="wangyuyan666/Miko"
BINARY="miko"
INSTALL_DIR="/usr/local/bin"
VERSION="latest"
CONFIG_SRC=""
PROFILE_NAME="default"
FROM_SOURCE="false"

usage() {
  cat <<'EOF'
miko one-line installer

Usage:
  curl -fsSL https://raw.githubusercontent.com/wangyuyan666/Miko/main/install.sh | bash
  curl -fsSL https://raw.githubusercontent.com/wangyuyan666/Miko/main/install.sh | bash -s -- [options]

Options:
  --config <url|file>   Add and activate a remote URL or local YAML config after install
  --name <name>         Profile name for --config (default: default)
  --dir <path>          Install directory (default: /usr/local/bin)
  --version <tag>       Release tag to install (default: latest)
  --from-source         Build from source with local Go toolchain
  -h, --help            Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --config)
      CONFIG_SRC="${2:-}"
      shift 2
      ;;
    --name)
      PROFILE_NAME="${2:-default}"
      shift 2
      ;;
    --dir)
      INSTALL_DIR="${2:-/usr/local/bin}"
      shift 2
      ;;
    --version)
      VERSION="${2:-latest}"
      shift 2
      ;;
    --from-source)
      FROM_SOURCE="true"
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage
      exit 1
      ;;
  esac
done

detect_platform() {
  local os arch
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m)"

  case "$os" in
    darwin|linux) ;;
    *)
      echo "Unsupported OS: $os" >&2
      exit 1
      ;;
  esac

  case "$arch" in
    x86_64|amd64) arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *)
      echo "Unsupported architecture: $arch" >&2
      exit 1
      ;;
  esac

  OS="$os"
  ARCH="$arch"
}

install_binary() {
  local src_bin="$1"
  mkdir -p "$INSTALL_DIR" 2>/dev/null || true
  if [[ -w "$INSTALL_DIR" ]]; then
    install -m 755 "$src_bin" "$INSTALL_DIR/$BINARY"
  else
    echo "Installing to $INSTALL_DIR requires sudo..."
    sudo mkdir -p "$INSTALL_DIR"
    sudo install -m 755 "$src_bin" "$INSTALL_DIR/$BINARY"
  fi
}

build_from_source() {
  local tmp_dir="$1"
  if ! command -v go >/dev/null 2>&1; then
    echo "Error: Go is not installed, and no prebuilt release binary could be downloaded." >&2
    echo "Please publish a GitHub Release (git tag v0.1.0 && git push --tags) or install Go 1.22+." >&2
    exit 1
  fi
  echo "Building $BINARY from source (https://github.com/${REPO}.git)..."
  git clone --depth 1 "https://github.com/${REPO}.git" "$tmp_dir/src"
  (
    cd "$tmp_dir/src"
    go build -trimpath -ldflags="-s -w" -o "$tmp_dir/$BINARY" ./cmd/miko
  )
}

download_release() {
  local tmp_dir="$1"
  local asset="${BINARY}_${OS}_${ARCH}.tar.gz"
  local url
  if [[ "$VERSION" == "latest" ]]; then
    url="https://github.com/${REPO}/releases/latest/download/${asset}"
  else
    url="https://github.com/${REPO}/releases/download/${VERSION}/${asset}"
  fi

  echo "Downloading ${asset} (${VERSION})..."
  if curl -fsSL "$url" -o "$tmp_dir/$asset"; then
    tar -xzf "$tmp_dir/$asset" -C "$tmp_dir"
    if [[ -f "$tmp_dir/$BINARY" ]]; then
      return 0
    fi
  fi
  return 1
}

TMP_DIR=""

cleanup() {
  if [[ -n "${TMP_DIR:-}" && -d "$TMP_DIR" ]]; then
    rm -rf "$TMP_DIR"
  fi
}

main() {
  detect_platform
  TMP_DIR="$(mktemp -d)"
  trap cleanup EXIT

  if [[ "$FROM_SOURCE" == "true" ]]; then
    build_from_source "$TMP_DIR"
  else
    if ! download_release "$TMP_DIR"; then
      echo "Prebuilt release not found for ${OS}/${ARCH}; falling back to building from source..."
      build_from_source "$TMP_DIR"
    fi
  fi

  install_binary "$TMP_DIR/$BINARY"
  echo "Installed $BINARY to $INSTALL_DIR/$BINARY"

  "$INSTALL_DIR/$BINARY" init

  if [[ -n "$CONFIG_SRC" ]]; then
    echo "Configuring profile '${PROFILE_NAME}' from: ${CONFIG_SRC}"
    if "$INSTALL_DIR/$BINARY" add "$PROFILE_NAME" "$CONFIG_SRC" --use 2>/dev/null; then
      :
    else
      "$INSTALL_DIR/$BINARY" replace "$PROFILE_NAME" "$CONFIG_SRC" --use
    fi
  fi

  echo ""
  echo "miko installed successfully! Launching miko..."
  if [[ -r /dev/tty && -w /dev/tty ]]; then
    "$INSTALL_DIR/$BINARY" </dev/tty
  else
    "$INSTALL_DIR/$BINARY" --help
  fi
}

main
