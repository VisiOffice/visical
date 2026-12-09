#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

if [[ -n "${ODIN_BIN:-}" && -x "$ODIN_BIN" ]]; then
  exec "$ODIN_BIN" "$@"
elif [[ -x "$ROOT/.tools/odin-dev-2026-12/odin" ]]; then
  exec "$ROOT/.tools/odin-dev-2026-12/odin" "$@"
elif [[ -x "$HOME/Code/oss/dagda/.tools/odin-dev-2026-12/odin" ]]; then
  exec "$HOME/Code/oss/dagda/.tools/odin-dev-2026-12/odin" "$@"
elif command -v odin >/dev/null 2>&1; then
  exec odin "$@"
else
  echo "Odin compiler not found. Run ./scripts/setup-odin.sh or set ODIN_BIN." >&2
  exit 1
fi
