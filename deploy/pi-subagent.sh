#!/usr/bin/env bash
set -euo pipefail
if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  printf '%s\n' '用法：bash deploy/pi-subagent.sh <可执行文件所在目录>' >&2
  exit 2
fi
scriptDir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
relativeDir="pi-agent/extensions/subagent"
src="$scriptDir/$relativeDir"
dest="$1/$relativeDir"
for name in index.ts agents.ts LICENSE; do
  if [ ! -f "$src/$name" ] || [ ! -r "$src/$name" ]; then
    printf '缺少可读的 pi 扩展文件：%s\n' "$src/$name" >&2
    exit 1
  fi
done
mkdir -p "$dest"
cp "$src/index.ts" "$src/agents.ts" "$src/LICENSE" "$dest/"
