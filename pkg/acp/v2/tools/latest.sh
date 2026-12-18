#!/usr/bin/env bash
set -euo pipefail

upstream=https://github.com/agentclientprotocol/typescript-sdk.git
ref=${1-latest}
if [[ "$ref" == main ]]; then
  refs=$(git ls-remote --exit-code "$upstream" refs/heads/main)
  revision=$(awk '$2 == "refs/heads/main" {print $1}' <<< "$refs")
elif [[ "$ref" == latest || "$ref" =~ ^v2\.[0-9]+\.[0-9]+$ ]]; then
  refs=$(git ls-remote --exit-code --tags --sort=-version:refname "$upstream" 'v2.*')
  tag="refs/tags/$ref"
  if [[ "$ref" == latest ]]; then
    tag=$(awk '$2 ~ /^refs\/tags\/v2\.[0-9]+\.[0-9]+$/ {print $2; exit}' <<< "$refs")
  fi
  revision=$(awk -v tag="$tag" '$2 == tag {commit = $1} $2 == tag "^{}" {peeled = $1} END {print peeled ? peeled : commit}' <<< "$refs")
else
  echo "Expected latest, main, or a v2.x.y release tag." >&2
  exit 1
fi

if [[ ! "$revision" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Cannot resolve TypeScript SDK ref $ref." >&2
  exit 1
fi
printf '%s\n' "$revision"
