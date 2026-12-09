#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

mkdir -p "$ROOT/core/build" "$ROOT/internal/core"

"$ROOT/scripts/odin.sh" build "$ROOT/core/wasm" \
  -target:freestanding_wasm32 \
  -no-entry-point \
  -o:size \
  -out:"$ROOT/core/build/visical_core.wasm"

cp "$ROOT/core/build/visical_core.wasm" "$ROOT/internal/core/visical_core.wasm"
if [[ -d "$ROOT/web/public" ]]; then
  cp "$ROOT/core/build/visical_core.wasm" "$ROOT/web/public/visical_core.wasm"
fi

ls -lh "$ROOT/internal/core/visical_core.wasm"
