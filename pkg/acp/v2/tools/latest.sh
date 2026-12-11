#!/usr/bin/env bash
set -euo pipefail

upstream=https://github.com/agentclientprotocol/typescript-sdk.git
refs=$(git ls-remote --tags --sort=-version:refname "$upstream" 'v2.*')
tag=$(awk '$2 ~ /^refs\/tags\/v2\.[0-9]+\.[0-9]+$/ { print $2; exit }' <<< "$refs")
if [[ -z "$tag" ]]; then
  echo "No ACP v2 release tag found." >&2
  exit 1
fi
revision=$(awk -v tag="$tag" '$2 == tag { commit = $1 } $2 == tag "^{}" { peeled = $1 } END { print peeled ? peeled : commit }' <<< "$refs")

printf '%s\n' "$revision"
