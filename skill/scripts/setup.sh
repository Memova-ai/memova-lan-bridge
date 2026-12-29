#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
BIN_DIR="$HOME/.memova-lan/bin"
BIN_PATH="$BIN_DIR/memova-lan"
RELEASE_BASE_URL="${MEMOVA_LAN_RELEASE_URL:-https://github.com/Memova-ai/memova-lan-bridge/releases/latest/download}"
CMD="${1:-check}"
FORCE="${2:-}"

has_bin=false
[[ -x "$BIN_PATH" ]] && has_bin=true

has_go=false
command -v go >/dev/null 2>&1 && has_go=true

has_repo=false
[[ -f "$REPO_ROOT/go.mod" && -f "$REPO_ROOT/cmd/memova-lan/main.go" ]] && has_repo=true

select_asset() {
  local os arch
  os="$(uname -s)"
  arch="$(uname -m)"
  case "${os}:${arch}" in
    Darwin:arm64) echo "memova-lan-darwin-arm64" ;;
    Darwin:x86_64) echo "memova-lan-darwin-x64" ;;
    *)
      printf '{"ok":false,"error":"unsupported platform: %s/%s"}\n' "$os" "$arch" >&2
      exit 1
      ;;
  esac
}

download_release_binary() {
  local asset tmpdir expected actual
  asset="$(select_asset)"
  tmpdir="$(mktemp -d)"
  # shellcheck disable=SC2064
  trap "rm -rf '$tmpdir'" RETURN

  curl -fsSL "$RELEASE_BASE_URL/SHA256SUMS.txt" -o "$tmpdir/SHA256SUMS.txt"
  expected="$(awk -v name="$asset" '$2 == name || $2 == "*"name { print $1; exit }' "$tmpdir/SHA256SUMS.txt")"
  if [[ -z "$expected" ]]; then
    printf '{"ok":false,"error":"checksum entry missing for %s in SHA256SUMS.txt"}\n' "$asset" >&2
    exit 1
  fi

  curl -fsSL "$RELEASE_BASE_URL/$asset" -o "$tmpdir/$asset"
  actual="$(shasum -a 256 "$tmpdir/$asset" | awk '{ print $1 }')"
  if [[ "$actual" != "$expected" ]]; then
    printf '{"ok":false,"error":"sha256 mismatch for %s (expected %s, got %s)"}\n' "$asset" "$expected" "$actual" >&2
    exit 1
  fi

  mkdir -p "$BIN_DIR"
  cp "$tmpdir/$asset" "$BIN_PATH"
  chmod +x "$BIN_PATH"
  xattr -d com.apple.quarantine "$BIN_PATH" 2>/dev/null || true
}

case "$CMD" in
  check)
    printf '{"binary":"%s","binary_ready":%s,"go_available":%s,"repo_root":"%s","repo_available":%s}\n' \
      "$BIN_PATH" "$has_bin" "$has_go" "$REPO_ROOT" "$has_repo"
    ;;
  install)
    if [[ "$has_bin" == "false" || "$FORCE" == "--force" ]]; then
      if [[ "$has_go" == "true" && "$has_repo" == "true" ]]; then
        mkdir -p "$BIN_DIR"
        (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$BIN_PATH" ./cmd/memova-lan)
        chmod +x "$BIN_PATH"
      else
        download_release_binary
      fi
      has_bin=true
    fi
    "$BIN_PATH" status >/dev/null
    printf '{"ok":true,"binary":"%s","binary_ready":true}\n' "$BIN_PATH"
    ;;
  *)
    printf 'Usage: %s <check|install> [--force]\n' "$0" >&2
    exit 2
    ;;
esac
