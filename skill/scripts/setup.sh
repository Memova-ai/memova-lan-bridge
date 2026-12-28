#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
BIN_DIR="$HOME/.memova-lan/bin"
BIN_PATH="$BIN_DIR/memova-lan"
CMD="${1:-check}"
FORCE="${2:-}"

has_bin=false
[[ -x "$BIN_PATH" ]] && has_bin=true

has_go=false
command -v go >/dev/null 2>&1 && has_go=true

has_repo=false
[[ -f "$REPO_ROOT/go.mod" && -f "$REPO_ROOT/cmd/memova-lan/main.go" ]] && has_repo=true

case "$CMD" in
  check)
    printf '{"binary":"%s","binary_ready":%s,"go_available":%s,"repo_root":"%s","repo_available":%s}\n' \
      "$BIN_PATH" "$has_bin" "$has_go" "$REPO_ROOT" "$has_repo"
    ;;
  install)
    if [[ "$has_bin" == "false" || "$FORCE" == "--force" ]]; then
      if [[ "$has_go" != "true" || "$has_repo" != "true" ]]; then
        printf '{"ok":false,"error":"cannot build memova-lan: need go and repository root at %s"}\n' "$REPO_ROOT" >&2
        exit 1
      fi
      mkdir -p "$BIN_DIR"
      (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$BIN_PATH" ./cmd/memova-lan)
      chmod +x "$BIN_PATH"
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
