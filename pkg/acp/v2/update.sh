#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
revision=${1-$(cat typescript/REVISION)}
if [[ $# -gt 1 || ! "$revision" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Usage: $0 [full 40-character TypeScript SDK commit SHA]" >&2
  exit 1
fi
ACP_UPSTREAM="$revision" go generate .
