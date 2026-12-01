#!/usr/bin/env bash
set -euo pipefail
scriptDir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
stage="$(mktemp -d)"
trap 'rm -rf -- "$stage"' EXIT
src="$scriptDir/pi-agent/extensions/subagent"
for dest in "$stage/release" "$stage/WorkflowTool.app/Contents/MacOS"; do
  mkdir -p "$dest/pi-agent/agents"
  printf '%s\n' user-authored > "$dest/pi-agent/agents/local.md"
  for attempt in 1 2; do
    bash "$scriptDir/pi-subagent.sh" "$dest"
  done
  for name in index.ts agents.ts LICENSE; do
    cmp "$src/$name" "$dest/pi-agent/extensions/subagent/$name"
  done
  test ! -e "$dest/pi-agent/models.json"
  test ! -e "$dest/pi-sessions"
  test "$(< "$dest/pi-agent/agents/local.md")" = user-authored
done
# 有旧产物时也必须报缺件，已有目的文件保持原样。
mkdir -p "$stage/broken/pi-agent/extensions/subagent"
cp "$scriptDir/pi-subagent.sh" "$stage/broken/"
cp "$src/index.ts" "$src/agents.ts" "$stage/broken/pi-agent/extensions/subagent/"
printf '%s\n' old-extension > "$stage/release/pi-agent/extensions/subagent/index.ts"
if bash "$stage/broken/pi-subagent.sh" "$stage/release" 2> "$stage/missing.err"; then
  printf '%s\n' '来源缺少 LICENSE，复制本应失败' >&2
  exit 1
fi
grep -q 'LICENSE' "$stage/missing.err"
test "$(< "$stage/release/pi-agent/extensions/subagent/index.ts")" = old-extension
