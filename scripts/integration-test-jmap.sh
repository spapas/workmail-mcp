#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$ROOT/tmp/integration-jmap"
BIN="$TMP/workmail-mcp"

cleanup() {
  rm -rf "$TMP"
}
trap cleanup EXIT

rm -rf "$TMP"
mkdir -p "$TMP"

cd "$ROOT"
go build -ldflags "-X main.version=integration" -o "$BIN" ./cmd/workmail

python3 "$ROOT/integration/mcp_jmap.py" "$BIN"

echo "OK: JMAP MCP integration test passed"
