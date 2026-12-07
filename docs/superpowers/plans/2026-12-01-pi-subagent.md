# pi Subagent Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 随 Workflow Tool 发布物分发 pi 的 subagent 扩展，并允许用户在 Settings → Agent 配置可选的默认子代理模型。

**Architecture:** pi 从 `<BaseDir>/pi-agent/extensions/subagent/index.ts` 自动加载随包扩展。子进程继续使用同一个 pi 安装和 agent 目录，并通过派发标记停止注册 `subagent`。Go 运行构造层同时派生模型注册 ID 和 CLI selector，Settings 保存到用户级 `auth.json`，手动运行、CLI、工作流与调度共用这条配置链。

**Tech Stack:** Go 1.25、Wails `v3.0.0-alpha2.119`、pi 1.6.0 TypeScript 扩展、React 19、Vitest、Bash（Windows 使用 Git Bash）。

## Global Constraints

- 保持现有 action / workflow / AI YAML schema 和 `runner.Runner` 接口。
- `AI_BASE_URL` / `AI_AUTH_KEY` / `AI_MODEL` 仍是三个必填键。`SUBAGENT_MODEL` 可选，模型优先级为 `agent.model` → `SUBAGENT_MODEL` → 父会话当前模型。
- `models.json` 保留 `${AI_AUTH_KEY}` 字面量；发布和测试均使用受控的文件清单，测试凭据使用假值。
- 扩展锁定上游 pi 1.6.0，保留 MIT 许可证。应用继续按现有 `AI_PI_BIN` → `pi/` → `PATH` 查找 pi。
- 改 Go DTO 后先生成 Wails bindings，再构建前端和后端。`frontend/bindings/` 是忽略的生成物。
- 前端静态文案只写 `frontend/src/i18n/locales/{zh,en}.json`。使用现有 Input 和 IconButton。
- 发布目录同时覆盖普通二进制目录与 `WorkflowTool.app/Contents/MacOS`。

## 文件分工

| 文件 | 职责 |
|---|---|
| `.gitignore`、`deploy/pi-agent/extensions/subagent/{index.ts,agents.ts,LICENSE}`、`deploy/pi-subagent.sh`、`deploy/{backend,macos-app}.sh` | 固定来源并把扩展放到二进制同级目录 |
| `internal/registry/subagent_model.go`、`internal/airun/{build,pi_setup}.go`、`internal/runner/ai_runner.go` | 输入校验、注册自定义模型、向 pi 传递最终 selector |
| `internal/api/config.go`、`frontend/src/context/ActionRunnerProvider.tsx`、`frontend/src/components/SettingsView.tsx`、两份 locale | 设置读写、Wails DTO 和表单 |
| `deploy/pi-subagent.test.{sh,mjs}`、`internal/airun/build_test.go`、`internal/runner/pi_runner_test.go`、`internal/api/agent_config_test.go`、`frontend/src/components/SettingsView.test.tsx` | 发布布局、扩展派发、Go 配置链和表单回归 |
| `docs/ai.md`、`deploy/README.md`、`CLAUDE.md` | 用户配置、运行边界、发布路径 |

---

### Task 1: 固定上游扩展并验证两个发布目录

**Files:** 新建 `deploy/pi-agent/extensions/subagent/{index.ts,agents.ts,LICENSE}`、`deploy/pi-subagent.sh`、`deploy/pi-subagent.test.sh`、`deploy/pi-subagent.test.mjs`；修改 `.gitignore:61`、`deploy/backend.sh:60`、`deploy/macos-app.sh:43`、`deploy/README.md:41`。

**Interfaces:** `bash deploy/pi-subagent.sh <可执行文件所在目录>` 写入 `pi-agent/extensions/subagent/{index.ts,agents.ts,LICENSE}`。扩展读取 `SUBAGENT_MODEL`，并向派发的进程写 `WORKFLOW_TOOL_SUBAGENT=1`。

- [ ] **Step 1: 写发布测试**。写入 `deploy/pi-subagent.test.sh`。

```bash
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
```

运行 `bash "deploy/pi-subagent.test.sh"`，预期因发布脚本缺失而失败。

- [ ] **Step 2: 获取固定版本源码**。在新的临时目录按公开 GitHub API 下载，核对 Git blob 后复制。`agents.ts` 与 `LICENSE` 保持上游原样。

```bash
set -euo pipefail
scratch="$(mktemp -d)"
ref=faac585884ae2c013a6b1400f3e9e77f10b34bac
upstream="repos/earendil-works/pi/contents"
example="packages/coding-agent/examples/extensions/subagent"
for name in index.ts agents.ts LICENSE; do
  case "$name" in
    index.ts) path="$example/$name"; blob=28dbc0e45070cb79ba619abdc97e490f33af9eec ;;
    agents.ts) path="$example/$name"; blob=b8a36598c61b524f4d4e9f4732e4ecf722191a59 ;;
    LICENSE) path="$name"; blob=b0a8e9b81083294360c69b4ec45d3d39a2b28197 ;;
  esac
  gh api -H 'Accept: application/vnd.github.raw+json' "$upstream/$path?ref=$ref" > "$scratch/$name"
  test "$(git hash-object "$scratch/$name")" = "$blob"
done
mkdir -p "deploy/pi-agent/extensions/subagent"
cp "$scratch/index.ts" "$scratch/agents.ts" "$scratch/LICENSE" "deploy/pi-agent/extensions/subagent/"
```

将 `.gitignore` 的 `pi-agent/` 替换为 `/pi-agent/`。运行 `git check-ignore -v "pi-agent/extensions/subagent/index.ts"`，预期命中根目录规则；运行 `git check-ignore "deploy/pi-agent/extensions/subagent/index.ts"`，预期退出码 1。保留 `$scratch/index.ts` 供本任务查看完整差异。

- [ ] **Step 3: 写实际加载和派发测试**。在 `deploy/pi-subagent.test.mjs` 写入以下脚本。它通过 pi 1.6.0 的真实 loader 检查自动发现，拦截的仅是模型调用所需的子 pi：上游 `getPiInvocation` 在 Node 下会以当前脚本路径重启，因此同一脚本的 `--mode` 分支可返回确定性结果。

```js
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, readFile, rm, writeFile, copyFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

if (process.argv.includes('--mode')) {
  const argv = process.argv.slice(2);
  const systemIndex = argv.indexOf('--append-system-prompt');
  const capture = {
    system: systemIndex < 0 ? '' : await readFile(argv[systemIndex + 1], 'utf8'),
    model: argv[argv.indexOf('--model') + 1],
    flags: ['--offline', '--no-approve', '--no-skills', '--no-session'].every(flag => argv.includes(flag)),
    marker: process.env.WORKFLOW_TOOL_SUBAGENT,
  };
  process.stdout.write(JSON.stringify({ type: 'message_end', message: {
    role: 'assistant', content: [{ type: 'text', text: JSON.stringify(capture) }],
    model: capture.model, stopReason: 'stop',
    usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { total: 0 } },
  } }) + '\n');
} else {
  const [pkg] = process.argv.slice(2);
  assert.ok(pkg, '提供 pi 1.6.0 npm 包的绝对路径');
  const metadata = JSON.parse(await readFile(join(pkg, 'package.json'), 'utf8'));
  assert.equal(metadata.version, '1.6.0');
  const agentDir = await mkdtemp(join(tmpdir(), 'workflow-tool-pi-'));
  try {
    const extensions = join(agentDir, 'extensions', 'subagent');
    await mkdir(extensions, { recursive: true });
    await mkdir(join(agentDir, 'agents'));
    for (const file of ['index.ts', 'agents.ts']) {
      await copyFile(new URL(`./pi-agent/extensions/subagent/${file}`, import.meta.url), join(extensions, file));
    }
    await writeFile(join(agentDir, 'agents', 'inherit.md'), '---\nname: inherit\ndescription: Test inheritance\n---\n');
    await writeFile(join(agentDir, 'agents', 'own.md'), '---\nname: own\ndescription: Test override\nmodel: workflow-tool/own\n---\n测试角色\n');
    process.env.PI_CODING_AGENT_DIR = agentDir;
    process.env.WORKFLOW_TOOL_AI_RULES = '守则夹具';
    const { discoverAndLoadExtensions } = await import(pathToFileURL(join(pkg, 'dist/core/extensions/loader.js')).href);
    const load = async () => {
      const result = await discoverAndLoadExtensions([], agentDir, agentDir);
      assert.deepEqual(result.errors, []);
      return result.extensions.flatMap(extension => Array.from(extension.tools.values()));
    };
    delete process.env.WORKFLOW_TOOL_SUBAGENT;
    const tool = (await load()).find(tool => tool.definition.name === 'subagent')?.definition;
    assert.ok(tool, '父进程须发现 subagent 工具');
    const ctx = { cwd: agentDir, hasUI: false, model: { provider: 'workflow-tool', id: 'parent' } };
    const run = async (agent, expected) => {
      const result = await tool.execute('test', { agent, task: '接受测试' }, undefined, undefined, ctx);
      assert.equal(result.details.isError, false, JSON.stringify(result));
      assert.deepEqual(JSON.parse(result.content[0].text), {
        model: expected, flags: true, marker: '1',
        system: agent === 'own' ? '守则夹具\n\n测试角色' : '守则夹具',
      });
    };
    process.env.SUBAGENT_MODEL = '';
    await run('inherit', 'workflow-tool/parent');
    process.env.SUBAGENT_MODEL = 'workflow-tool/default';
    await run('inherit', 'workflow-tool/default');
    await run('own', 'workflow-tool/own');
    const project = await tool.execute('test', { agent: 'own', task: '接受测试', agentScope: 'both' }, undefined, undefined, ctx);
    assert.equal(project.details.isError, true);
    process.env.WORKFLOW_TOOL_SUBAGENT = '1';
    assert.equal((await load()).some(tool => tool.definition.name === 'subagent'), false);
  } finally {
    await rm(agentDir, { recursive: true, force: true });
  }
}
```

使用 `node "deploy/pi-subagent.test.mjs" "$HOME/.pi/agent/install/releases/1.6.0/node_modules/@earendil-works/pi-coding-agent"`。如果 pi 安装在其他位置，唯一路径参数取对应 1.6.0 npm 包根目录。预期上游原版通过加载但在 flags/marker 断言失败。

- [ ] **Step 4: 修改 fork**。在 `index.ts` 文件头加 `// Forked from https://github.com/earendil-works/pi (v1.6.0, faac585884ae2c013a6b1400f3e9e77f10b34bac), MIT.`。在 `runSingleAgent` 改写 argv 和模型选择。只有继承父会话模型时同时继承 thinking 参数。

```ts
const args: string[] = ['--mode', 'json', '-p', '--no-session', '--offline', '--no-approve', '--no-skills'];
const explicitModel = agent.model?.trim();
const configuredModel = process.env.SUBAGENT_MODEL?.trim();
const inheritsDispatchConfig = !explicitModel && !configuredModel;
const model = explicitModel || configuredModel || dispatchDefaults.model;
if (model) args.push('--model', model);
```

在上游 `spawn(invocation.command, invocation.args, { ... })` 的 options 加入 `env: { ...process.env, WORKFLOW_TOOL_SUBAGENT: '1' },`。在 `export default function (pi: ExtensionAPI) {` 后立即插入 `if (process.env.WORKFLOW_TOOL_SUBAGENT === '1') return;`。扩展自动加载在这个守卫之后注册工具。保留上游等待子进程退出、处理取消信号和清理临时提示词文件的流程。

在 `runSingleAgent` 的外层 `try` 中，用以下代码替换原先只取 `agent.systemPrompt` 的区块。复用上游临时文件传递守则与角色，Task 2 注入 `WORKFLOW_TOOL_AI_RULES`。

```ts
const childSystemPrompt = [process.env.WORKFLOW_TOOL_AI_RULES ?? '', agent.systemPrompt]
  .map(part => part.trim())
  .filter(Boolean)
  .join('\n\n');
if (childSystemPrompt) {
  const tmp = await writePromptToTempFile(agent.name, childSystemPrompt);
  tmpPromptDir = tmp.dir;
  tmpPromptPath = tmp.filePath;
  args.push('--append-system-prompt', tmpPromptPath);
}
```

在 `execute` 的第一行 `const agentScope: AgentScope = params.agentScope ?? "user";` 后插入如下检查。这样 JSON 无 UI 时也限定为部署方维护的代理定义。工具的描述把项目作用域那一行替换为 `"Only agents from this directory may run in Workflow Tool.",`，移除仅用于该行的 `CONFIG_DIR_NAME` 导入。参数保留以便对旧调用给出明确错误。

```ts
if (agentScope !== 'user') {
  return {
    content: [{ type: 'text', text: 'Workflow Tool 仅允许从 pi-agent/agents/ 派发子代理。' }],
    details: { mode: 'single', results: [], isError: true } satisfies SubagentDetails,
  };
}
```

核对完整 `diff -u "$scratch/index.ts" "deploy/pi-agent/extensions/subagent/index.ts"`。重新运行 Step 3，预期退出 0，覆盖真实 loader、三个优先级、固定 flags、子进程标记和作用域。

- [ ] **Step 5: 接入发布脚本**。写入 `deploy/pi-subagent.sh`。

```bash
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
mkdir -p "$dest"
cp "$src/index.ts" "$src/agents.ts" "$src/LICENSE" "$dest/"
```

在 `deploy/backend.sh` 的完成消息前加入 `bash "$SCRIPT_DIR/pi-subagent.sh" "$ROOT"`。在 `deploy/macos-app.sh` 拷贝 `fragments.yaml` 后加入 `bash "$SCRIPT_DIR/pi-subagent.sh" "$MACOS"`。在 `deploy/README.md` 产物表增加一行 `| pi-agent/extensions/subagent/ | pi 1.6.0 扩展与 MIT 许可证，普通产物和 .app 均与可执行文件同级 |`。

- [ ] **Step 6: 验证发布产物**。运行 `bash -n "deploy/pi-subagent.sh" && bash -n "deploy/backend.sh" && bash -n "deploy/macos-app.sh" && bash "deploy/pi-subagent.test.sh"`，预期均退出 0。下一级的真实构建验收见 Task 4。复制前先检查清单中三个来源文件均可读，缺失时在触碰目的目录前退出。将以下预检放在 `mkdir -p "$dest"` 前，以免缺件时只更新了部分旧扩展。

```bash
for name in index.ts agents.ts LICENSE; do
  if [ ! -f "$src/$name" ] || [ ! -r "$src/$name" ]; then
    printf '缺少可读的 pi 扩展文件：%s\n' "$src/$name" >&2
    exit 1
  fi
done
```

### Task 2: 从 Agent 配置派生模型注册与运行环境

**Files:** 新建 `internal/registry/subagent_model.go`。修改 `internal/airun/{build,pi_setup,rules,build_test,pi_setup_test}.go`、`internal/runner/{ai_runner,pi_runner_test,pi_events,pi_events_test}.go`。

**Interfaces:** `registry.NormalizeSubagentModel(raw string) (string, error)` 校验并去除两端空白。`setupPI(baseDir string, global map[string]string, subagentID string)` 和 `writePIModels(agentDir, baseURL, model, subagentID string)` 接收本 provider 的可选裸 ID。`runner.AIConfig.SubagentModel` 接收最终 selector 或空串。

- [ ] **Step 1: 写构造回归测试**。在 `internal/airun/build_test.go` 补 `encoding/json` 和 `reflect`，追加以下测试。

```go
func TestBuildSubagentModel(t *testing.T) {
	for _, tc := range []struct {
		name, global, auth, selector, extraID string
		invalid bool
	}{
		{name: "缺省"},
		{name: "同模型", auth: "M-TEST", selector: "workflow-tool/M-TEST"},
		{name: "用户配置覆盖", global: "old", auth: " S ", selector: "workflow-tool/S", extraID: "S"},
		{name: "全局回退", global: "fallback", selector: "workflow-tool/fallback", extraID: "fallback"},
		{name: "本 provider", auth: "workflow-tool/org/sub", selector: "workflow-tool/org/sub", extraID: "org/sub"},
		{name: "其他 provider", auth: "other/M", selector: "other/M"},
		{name: "非法空格", auth: "bad model", invalid: true},
		{name: "空 ID", auth: "workflow-tool/", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			global := piGlobal(t, dir, "")
			global[registry.SubagentModelKey] = tc.global
			lt := loadTask(t, "id: demo\ntitle: 演示\nprompt: hi\n")
			r, err := Build(context.Background(), lt, Deps{
				BaseDir: dir,
				AgentConfig: func() (map[string]string, error) {
					return map[string]string{registry.SubagentModelKey: tc.auth}, nil
				},
			}, Options{Global: global})
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), registry.SubagentModelKey) {
					t.Fatalf("非法模型应早失败: %v", err)
				}
				return
			}
			if err != nil { t.Fatal(err) }
			if r.Cfg.SubagentModel != tc.selector { t.Fatalf("selector = %q, want %q", r.Cfg.SubagentModel, tc.selector) }
			if global[registry.SubagentModelKey] != tc.global { t.Fatal("修改了输入配置") }
			raw, err := os.ReadFile(filepath.Join(dir, "pi-agent", "models.json"))
			if err != nil { t.Fatal(err) }
			var models piModelsFile
			if err := json.Unmarshal(raw, &models); err != nil { t.Fatal(err) }
			provider := models.Providers[piProviderID]
			want := []piProviderModel{{ID: "M-TEST"}}
			if tc.extraID != "" { want = append(want, piProviderModel{ID: tc.extraID}) }
			if !reflect.DeepEqual(provider.Models, want) || provider.APIKey != "${AI_AUTH_KEY}" {
				t.Fatalf("provider = %+v, want models %v 和密钥插值", provider, want)
			}
		})
	}
}
```

在 `internal/runner/pi_runner_test.go` 追加下列测试，若 import 尚无 `os/exec` 则补齐。用 `exec.Cmd.Environ()` 检查实际最后一层去重后的值。

```go
func TestPIEnvProtectsSubagentConfig(t *testing.T) {
	t.Setenv("SUBAGENT_MODEL", "ambient")
	t.Setenv("WORKFLOW_TOOL_SUBAGENT", "1")
	for _, selector := range []string{"", "workflow-tool/S"} {
		cfg := AIConfig{
			SubagentModel: selector,
			Rules: "本次运行守则",
			Inputs: map[string]any{"SUBAGENT_MODEL": "param"},
			Env: map[string]string{"SUBAGENT_MODEL": "yaml", "WORKFLOW_TOOL_SUBAGENT": "1", "WORKFLOW_TOOL_AI_RULES": "yaml"},
		}
		cmd := &exec.Cmd{Env: piEnv(cfg)}
		values := map[string]string{}
		for _, entry := range cmd.Environ() {
			key, value, _ := strings.Cut(entry, "=")
			values[key] = value
		}
		if values["SUBAGENT_MODEL"] != selector || values["WORKFLOW_TOOL_SUBAGENT"] != "0" {
			t.Fatalf("管理变量值错误，SUBAGENT_MODEL=%q，WORKFLOW_TOOL_SUBAGENT=%q", values["SUBAGENT_MODEL"], values["WORKFLOW_TOOL_SUBAGENT"])
		}
		if values["WORKFLOW_TOOL_AI_RULES"] != cfg.Rules {
			t.Fatal("子代理应收到本次运行的无人值守守则")
		}
	}
}
```

运行 `go test ./internal/airun ./internal/runner -run 'TestBuildSubagentModel|TestPIEnvProtectsSubagentConfig'`，预期编译因新字面量字段和键未定义而失败。

- [ ] **Step 2: 加入共用的配置校验**。新建 `internal/registry/subagent_model.go`。

```go
package registry

import (
	"fmt"
	"strings"
	"unicode"
)

const SubagentModelKey = "SUBAGENT_MODEL"

// NormalizeSubagentModel 校验可选模型引用并去掉两端的空白。
func NormalizeSubagentModel(raw string) (string, error) {
	model := strings.TrimSpace(raw)
	if model == "" {
		return "", nil
	}
	if strings.ContainsFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", fmt.Errorf("%s 必须是模型 ID 或 provider/ID，且不能包含空白或控制字符", SubagentModelKey)
	}
	for _, part := range strings.Split(model, "/") {
		if part == "" {
			return "", fmt.Errorf("%s 的模型引用不能包含空路径段", SubagentModelKey)
		}
	}
	return model, nil
}
```

- [ ] **Step 3: 让注册和 env 使用同一个解析结果**。在 `internal/airun/pi_setup.go` 引入 `workflow-tool/internal/registry` 并添加以下函数。`provider/ID` 只按第一个 `/` 拆分。如网关 ID 自带斜杠，在 Settings 中填 `workflow-tool/<完整 ID>`。

```go
func subagentModelRef(raw string) (selector, registrationID string, err error) {
	model, err := registry.NormalizeSubagentModel(raw)
	if err != nil || model == "" {
		return "", "", err
	}
	provider, id, qualified := strings.Cut(model, "/")
	if !qualified {
		return piProviderID + "/" + model, model, nil
	}
	if provider == piProviderID {
		return model, id, nil
	}
	return model, "", nil
}
```

`Build` 在 `global = resolveGlobalExcludingSecrets(...)` 后立即加入以下代码，保持 `global` 为模板查找源的原语义。

```go
subagentSelector, subagentID, err := subagentModelRef(global[registry.SubagentModelKey])
if err != nil {
	return nil, err
}
```

`setupPI` 声明改为 `func setupPI(baseDir string, global map[string]string, subagentID string) (piBin, model, agentDir, sessionDir string, err error)`，Build 传 `setupPI(deps.BaseDir, global, subagentID)`，在 `runner.AIConfig` 字面量加 `SubagentModel: subagentSelector,`。`setupPI` 内传 `writePIModels(agentDir, baseURL, model, subagentID)`。改 `writePIModels` 声明与注册列表如下，沿用其余原子写入代码。

```go
func writePIModels(agentDir, baseURL, model, subagentID string) error {
	models := []piProviderModel{{ID: model}}
	if subagentID != "" && subagentID != model {
		models = append(models, piProviderModel{ID: subagentID})
	}
	mf := piModelsFile{Providers: map[string]piProviderCfg{
		piProviderID: {
			BaseURL: baseURL,
			API: "openai-completions",
			APIKey: "${" + cfgKeyAuthKey + "}",
			Models: models,
		},
	}}
```

在 `pi_setup_test.go` 的三个 `writePIModels(...)` 调用末尾补 `, ""`；两个 `setupPI(...)` 调用末尾也补 `, ""`。`agentKeysIn` 的键列表末尾加 `registry.SubagentModelKey`，让已有迁移告警覆盖全局回退键。

在 `runner.AIConfig` 加 `SubagentModel string // 子代理模型引用；空串继承父会话`，将 `piEnv` 改为以下版本。`os/exec` 用后出现的同名键，Windows 大小写规则也由它处理。

```go
func piEnv(cfg AIConfig) []string {
	env := buildEnv(cfg.Inputs, cfg.Env, filepath.Join(cfg.BaseDir, binDirName))
	if cfg.AgentDir != "" {
		env = append(env, "PI_CODING_AGENT_DIR="+cfg.AgentDir)
	}
	return append(env,
		"SUBAGENT_MODEL="+cfg.SubagentModel,
		"WORKFLOW_TOOL_SUBAGENT=0",
		"WORKFLOW_TOOL_AI_RULES="+cfg.Rules,
	)
}
```

将 `internal/airun/rules.go` 中默认守则第 2 条改为 `2. 进程退出即任务结束。禁止使用定时唤醒、循环调度和后台子代理等在本次调用结束后继续运行的机制。若有 subagent 工具，可派发子任务，等待它返回后再提交结论。` 保留 `LoadRules` 从 `ai-rules.md` 读取自定义规则的现有行为。

- [ ] **Step 4: 验证共享模型配置重写**。在 `internal/airun/pi_setup_test.go` 追加测试。共享目录原子替换可避免半份文件，无法给跨进程的父子模型池提供同一快照。沿用当前目录布局。发布手册要求同一 BaseDir 的 AI 运行全部结束后再切换网关或模型，并在 Task 4 验证相邻运行之间的清空与重写。

```go
func TestWritePIModelsRemovesClearedSubagent(t *testing.T) {
	dir := t.TempDir()
	const baseURL = "http://127.0.0.1:8000/v1"
	if err := writePIModels(dir, baseURL, "main", "old-sub"); err != nil {
		t.Fatal(err)
	}
	if err := writePIModels(dir, baseURL, "main", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file piModelsFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if models := file.Providers[piProviderID].Models; len(models) != 1 || models[0].ID != "main" {
		t.Fatalf("清空后的模型列表 = %+v", models)
	}
}
```

- [ ] **Step 5: 保留真实 pi 工具失败标记**。修改 `internal/runner/pi_events_test.go` 的 `TestPiEventParserToolEvents`，将第一条工具结果输入改为 `{"type":"tool_execution_end","toolCallId":"call_1","isError":true,"result":{"content":"1\tname: frontend"}}`。将第一条结果检查改为 `if res.ID != "call_1" || !res.IsError {`，保留第二条嵌套标记用例。先运行 `go test ./internal/runner -run '^TestPiEventParserToolEvents$'`，预期顶层标记断言失败。接着修改 `internal/runner/pi_events.go`，在 `piLine` 增加 ``ToolIsError *bool `json:"isError"` ``，分派改为 `p.emitToolResult(l.ToolCallID, l.Result, l.ToolIsError, emit)`，方法签名改为 `func (p *piEventParser) emitToolResult(id string, res *piToolResult, eventIsError *bool, emit EmitFunc)`。紧接现有 `if res != nil` 区块追加：

```go
if eventIsError != nil {
	isErr = *eventIsError
}
```

顶层字段权威，缺席时沿用嵌套字段，前端及落盘 payload 维持原形状。工具失败只影响工具结果，一次 AI 运行仍可由父会话接着处理并成功结束。

- [ ] **Step 6: 运行 Go 回归**。用 `gofmt` 与 `goimports` 格式化本任务 Go 文件。运行 `go test -race -cover ./internal/registry ./internal/airun ./internal/runner`，预期新增与既有用例通过。

### Task 3: Settings → Agent 保存和清空可选模型

**Files:** 修改 `internal/api/{config,agent_config_test}.go`、`frontend/src/context/ActionRunnerProvider.tsx`、`frontend/src/components/{SettingsView,SettingsView.test}.tsx`、`frontend/src/i18n/locales/{zh,en}.json`。重新生成 `frontend/bindings/`。

**Interfaces:** `AgentConfig.SubagentModel string` 的 JSON 字段为 `subagentModel`。`saveAgentConfig(cfg: Omit<AgentConfig, "extra">): Promise<void>`。非法模型值返回错误并保留设置草稿和已有文件。

- [ ] **Step 1: 写 API 和组件失败测试**。

给 `TestGetAgentConfigMissingFileIsEmpty` 的零值断言加入 `cfg.SubagentModel != ""`。在 `TestSetAgentConfigRoundTrip` 的 `in` 增加 `SubagentModel: "GLM-Sub"`，键清单增加 `"SUBAGENT_MODEL"`，round-trip 条件增加 `got.SubagentModel != in.SubagentModel`。在同文件追加：

```go
func TestSetAgentConfigSubagentModelClearsAndRejectsInvalid(t *testing.T) {
	svc, _ := newAgentSvc(t)
	if err := svc.SetAgentConfig(AgentConfig{
		Model: "main", SubagentModel: " ok ", Extra: map[string]string{"FUTURE": "v", "SUBAGENT_MODEL": "other"},
	}); err != nil { t.Fatal(err) }
	if err := svc.SetAgentConfig(AgentConfig{SubagentModel: "bad model"}); err == nil {
		t.Fatal("应拒绝非法模型")
	}
	got, err := svc.GetAgentConfig()
	if err != nil { t.Fatal(err) }
	if got.Model != "main" || got.SubagentModel != "ok" || got.Extra["FUTURE"] != "v" || len(got.Extra) != 1 {
		t.Fatalf("已保存配置没有保留: %+v", got)
	}
	if err := svc.SetAgentConfig(AgentConfig{Model: "main"}); err != nil { t.Fatal(err) }
	got, err = svc.GetAgentConfig()
	if err != nil { t.Fatal(err) }
	if got.SubagentModel != "" || got.Extra["FUTURE"] != "v" { t.Fatalf("清空后配置不符: %+v", got) }
}
```

在 `TestRunAiUsesAgentConfig` 保存的夹具中增加 `SubagentModel: "M-SUB"`。在成功断言后追加，验证 Settings 保存的值在下一次运行进入实际生成的模型池：

```go
models, err := os.ReadFile(filepath.Join(svc.baseDir, "pi-agent", "models.json"))
if err != nil {
	t.Fatal(err)
}
if !strings.Contains(string(models), `"id": "M-SUB"`) {
	t.Fatal("下一次 RunAi 未注册用户保存的子代理模型")
}
```

在 `SettingsView.test.tsx` 把 `beforeEach` 的 Agent mock 补 `subagentModel: "GLM-Sub"`，原保存用例的预期载荷也补这个字段；原渲染用例补 `expect(screen.getByRole("textbox", { name: "子代理模型" })).toHaveValue("GLM-Sub");`。在同一个 `describe` 加：

```tsx
it("显示保存失败并允许保留草稿后重试", async () => {
  const user = userEvent.setup();
  mockSetAgentConfig.mockRejectedValueOnce(new Error("invalid model"));
  renderView();
  const field = await screen.findByRole("textbox", { name: "子代理模型" });
  const save = screen.getByRole("button", { name: "保存 Agent 配置" });
  await user.clear(field);
  await user.click(save);
  expect(await screen.findByRole("alert")).toHaveTextContent("保存 Agent 配置失败");
  expect(field).toHaveValue("");
  expect(save).toBeEnabled();
  await user.click(save);
  expect(mockSetAgentConfig).toHaveBeenLastCalledWith({
    baseUrl: "http://gw:8000/v1", authKey: "k-123", model: "GLM-5.3-Flash", subagentModel: "", extra: undefined,
  });
  expect(screen.queryByRole("alert")).toBeNull();
  expect(save).toBeDisabled();
});
```

运行 `go test ./internal/api -run 'Test(Get|Set|RunAiUses)?AgentConfig'`，预期新字段尚未定义；运行 `(cd "frontend" && npm test -- SettingsView)`，预期找不到「子代理模型」。

- [ ] **Step 2: 实现 API 并更新 bindings**。

在 `AgentConfig` 的 `Model` 后加 `SubagentModel string \`json:"subagentModel"\` // 可选的子代理默认模型`。`agentConfigFromKV` 的字段初始化增加 `SubagentModel: kv[registry.SubagentModelKey],`。用以下函数在读写两边识别已知键。

```go
func isKnownAgentConfigKey(key string) bool {
	switch key {
	case "AI_BASE_URL", "AI_AUTH_KEY", "AI_MODEL", registry.SubagentModelKey:
		return true
	default:
		return false
	}
}
```

在 `SetAgentConfig` 既有 `registry.LoadAuth` 错误检查后，插入以下代码，替换现有三键赋值与 `Extra` 循环，其余 `registry.SaveAuth` 保留。

```go
subagentModel, err := registry.NormalizeSubagentModel(cfg.SubagentModel)
if err != nil {
	return err
}
for key, value := range cfg.Extra {
	if !isKnownAgentConfigKey(key) {
		kv[key] = value
	}
}
kv["AI_BASE_URL"] = cfg.BaseURL
kv["AI_AUTH_KEY"] = cfg.AuthKey
kv["AI_MODEL"] = cfg.Model
kv[registry.SubagentModelKey] = subagentModel
```

在 `agentConfigFromKV` 循环用 `if isKnownAgentConfigKey(k) { continue }` 替换三个键的串联判断。将相关注释中的「三键」改为「三项必填配置与一个可选模型」。格式化 Go 文件，运行 `go test -race -cover ./internal/api -run 'Test(Get|Set|RunAiUses)?AgentConfig'`，预期通过。执行 `wails3 generate bindings`，再执行 `rg -n 'subagentModel' "frontend/bindings/workflow-tool/internal/api/models.js"`，预期存在字符串属性。

- [ ] **Step 3: 实现前端字段**。

在 `ActionRunnerProvider.tsx` 用 `Omit<AgentConfig, "extra">` 替换 `saveAgentConfig` 接口和实现处的入参类型，`useState<AgentConfig>` 初值加入 `subagentModel: "",`。在 `SettingsView.tsx` 用 `import { useId, useState } from "react";` 并添加 `import type { AgentConfig } from "../../bindings/workflow-tool/internal/api/models.js";`。以以下代码替换 `AgentDraft` 与 `draftOf`。

```tsx
type AgentDraft = Omit<AgentConfig, "extra">;
const draftOf = (cfg: AgentConfig): AgentDraft => ({
  baseUrl: cfg.baseUrl,
  authKey: cfg.authKey,
  model: cfg.model,
  subagentModel: cfg.subagentModel,
});
```

在草稿状态后增加 `const subagentModelId = useId();` 和 `const [hasSaveError, setHasSaveError] = useState(false);`。在 `updateAgent` 增加 `setHasSaveError(false);`。将保存函数替换为：

```tsx
const saveAgent = async () => {
  setHasSaveError(false);
  try {
    await saveAgentConfig({ ...draft, subagentModel: draft.subagentModel.trim() });
    setDirty(false);
  } catch {
    setHasSaveError(true);
  }
};
```

在现有主模型输入框和帮助文案之间加入：

```tsx
<div className="space-y-1.5">
  <label htmlFor={subagentModelId} className="text-xs text-muted-foreground">
    {t("settings.agentSubagentModel")}
  </label>
  <Input
    id={subagentModelId}
    className="h-8 font-mono text-xs"
    value={draft.subagentModel}
    onChange={(event) => updateAgent("subagentModel", event.target.value)}
    placeholder={t("settings.agentSubagentModelPlaceholder")}
  />
</div>
{hasSaveError && (
  <p role="alert" className="font-mono text-[11px] text-destructive">
    {t("settings.agentSaveFailed")}
  </p>
)}
```

`frontend/src/i18n/locales/zh.json` 在 `settings.agentModelPlaceholder` 后增加：

```json
"settings.agentSubagentModel": "子代理模型",
"settings.agentSubagentModelPlaceholder": "可选，例如 GLM-5.3-Flash",
"settings.agentSaveFailed": "保存 Agent 配置失败，请检查模型格式和配置文件。",
```

`frontend/src/i18n/locales/en.json` 同处增加：

```json
"settings.agentSubagentModel": "Subagent model",
"settings.agentSubagentModelPlaceholder": "Optional, e.g. GLM-5.3-Flash",
"settings.agentSaveFailed": "Could not save Agent settings. Check the model format and configuration file.",
```

- [ ] **Step 4: 运行组件、类型和 lint 回归**。执行 `(cd "frontend" && npm test -- SettingsView && npm run lint && npx tsc -p tsconfig.app.json --noEmit)`，预期均通过。由 Go、TypeScript 和安全审查分别核对保存验证、生成类型与新增字段的错误处理。

### Task 4: 同步用户文档并验证完整入口

**Files:** 修改 `docs/ai.md:203`、`deploy/README.md`、`CLAUDE.md`。新建 `deploy/pi-subagent.smoke.mjs`，使用前面各任务的测试和发布脚本。

**Interfaces:** 接受 `agent.model` 原生 pi 引用、Settings 的裸 ID 或 `provider/ID`；文档明确可执行文件旁的代理定义路径与运行前提。

- [ ] **Step 1: 写配置和派发说明**。在 `docs/ai.md` 将「配置（Agent 三键）」改为「配置（Agent）」；配置表加如下行，存放、编辑和合并说明覆盖可选字段。把文末生效项改为 `Agent 配置（~/.workflow-tool/auth.json）：设置页「Agent」分类保存后下一次运行读取，同样支持直接编辑该文件。` CLI 节描述同一份 Agent 配置，并沿用原有 `--base-dir` 与用户目录行为。

```markdown
| `SUBAGENT_MODEL` | 可选，`workflow-tool` provider 下的裸模型 ID，或 `provider/ID`。网关 ID 自带斜杠时写 `workflow-tool/<完整 ID>`。 |
```

在表后增加 `用户级配置优先。若 config.yaml 中也填了 SUBAGENT_MODEL，用户级留空时回退到该值；两处均为空时使用父会话模型。` 在「运行机制」#5 描述 `models.json` 注册 `AI_MODEL` 和可选的同 provider 子代理 ID（重复时只注册一次），外部 provider 的模型和凭据由 pi 自行解析。紧接「产出」后新增：

````markdown
## 子代理

随包扩展位于可执行文件同级的 `pi-agent/extensions/subagent/`。pi 1.6.0 自动加载扩展；复制普通二进制发布物时需带上该目录。macOS 应用包把它放在 `WorkflowTool.app/Contents/MacOS/` 下。旧发布物仍可运行 AI 任务，加入该目录后可使用 `subagent` 工具。

在同级 `pi-agent/agents/` 写入一个或多个 Markdown 定义，供 single、parallel 和 chain 派发使用。该路径随 `BaseDir` 变化。`name` 和 `description` 必填，`tools` 可用逗号分隔或 YAML 数组，建议列出任务所需工具。

```markdown
---
name: summary
description: 总结输入文本
tools: [read]
---
把输入总结为三条事实。
```

可选的 `model` 按 pi 原生模型引用解析，例如 `model: workflow-tool/GLM-5.3-Flash`，对应模型须已在 pi 的模型池中。模型优先级依次为定义中的 `model`、Settings → Agent 的「子代理模型」、父会话当前模型。

父会话等待整次工具调用返回后继续。子代理使用相同的 agent 目录，其系统提示包含本次运行的守则及代理定义自己的角色。父任务的 `system` 和显式绑定的 skills 仅作用于父会话。`--no-session` 关闭子会话落盘。`--offline --no-approve --no-skills` 保持无人值守启动约定。随包扩展在子进程跳过 `subagent` 注册。工具失败显示在工具结果中，父会话可以继续处理。子代理拥有运行用户的系统权限，定义与工作目录应由部署方管理。

同一 BaseDir 的父子进程共用 `models.json`。在切换网关或模型前，先等该 BaseDir 的 AI 运行全部结束，再启动下一次运行。运行中切换后启动其他任务，可能让尚未派发的子进程读到新端点或模型目录。原子替换只保证文件完整性。
````

将 `docs/ai.md` 的内置守则第 2 条替换为 Task 2 的同一行文字。在守则说明末尾加 `自定义 ai-rules.md 按原文生效。如果文件仍要求所有工作在当前进程内完成，启用 subagent 前应调整该约束。` 在 `CLAUDE.md` 的 AI 任务项补一句 `随包 subagent 扩展由 pi 从 pi-agent/extensions/ 自动发现。启用时由用户维护 pi-agent/agents/ 定义，选模与派发规则见 docs/ai.md。` 在 exe 目录约定追加 `Agent 配置中的 SUBAGENT_MODEL 与三项必填配置共用用户级 auth.json。` 在 `deploy/README.md` 产物说明增加 `打包脚本交付扩展文件。pi 由现有 AI_PI_BIN → 应用同级 pi/ → PATH 规则查找。发布前对实际解析到的二进制运行回环冒烟。代理定义由用户放入 pi-agent/agents/。切换网关或模型前等同一应用目录的 AI 运行结束。`

- [ ] **Step 2: 构建并验证两个布局**。在干净的构建目录先执行 `bash "deploy/build.sh"`，生成 bindings 和 `frontend/dist` 后编译 Go。macOS 上执行 `bash "deploy/macos-app.sh"`。对两个 macOS 布局执行以下检查。Windows Git Bash 只检查普通布局，二进制名为 `workflow-tool.exe`。

```bash
for name in index.ts agents.ts LICENSE; do
  src="deploy/pi-agent/extensions/subagent/$name"
  cmp "$src" "pi-agent/extensions/subagent/$name" || exit 1
  cmp "$src" "WorkflowTool.app/Contents/MacOS/pi-agent/extensions/subagent/$name" || exit 1
done
```

- [ ] **Step 3: 运行全量检查与覆盖率**。构建生成 `frontend/dist` 后执行 `go test -race -cover ./...`。执行 `(cd "frontend" && npm run lint && npx tsc -p tsconfig.app.json --noEmit && npm test)` 和 `bash "deploy/pi-subagent.test.sh"`。执行 `node "deploy/pi-subagent.test.mjs" "$HOME/.pi/agent/install/releases/1.6.0/node_modules/@earendil-works/pi-coding-agent"`。预期全部通过，Go 记录受影响逻辑的实际覆盖率并核对 80% 最低要求。

- [ ] **Step 4: 验证真实父子请求**。写 `deploy/pi-subagent.smoke.mjs`。用回环假网关和临时 `auth.json`，CLI 与两个 pi 进程正常运行。代理定义刻意省略 `tools`，由请求中的工具列表证明递归守卫生效。

```js
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { cp, mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { promisify } from 'node:util';

const [appArg, piArg] = process.argv.slice(2);
assert.ok(appArg && piArg, '用法：node deploy/pi-subagent.smoke.mjs <Workflow Tool 可执行文件> <实际 pi 可执行文件>');
const app = resolve(appArg);
const pi = resolve(piArg);
const run = promisify(execFile);
const smokeDir = await mkdtemp(join(tmpdir(), 'workflow-tool-subagent-smoke-'));
const agentDir = join(smokeDir, 'pi-agent');
const userDir = join(smokeDir, 'user');
const MAIN = 'smoke-main';
const SUB = 'smoke-sub';
let requests = [];
let gatewayError;
const gateway = createServer(async (req, res) => {
  try {
    assert.equal(req.url, '/v1/chat/completions');
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    requests = [...requests, body];
    const isFirst = requests.length === 1;
    const toolCall = {
      index: 0, id: 'call_smoke', type: 'function',
      function: { name: 'subagent', arguments: JSON.stringify({ agent: 'summary', task: '总结输入' }) },
    };
    const delta = isFirst ? { tool_calls: [toolCall] } : { content: requests.length === 2 ? 'child-ok' : 'parent-ok' };
    const frame = (data, finishReason) => `data: ${JSON.stringify({
      id: 'chatcmpl-smoke', object: 'chat.completion.chunk', created: 1, model: body.model,
      choices: [{ index: 0, delta: data, finish_reason: finishReason }],
    })}\n\n`;
    res.writeHead(200, { 'content-type': 'text/event-stream' });
    res.end(frame({ role: 'assistant', ...delta }, null) + frame({}, isFirst ? 'tool_calls' : 'stop') + 'data: [DONE]\n\n');
  } catch (error) {
    gatewayError = error;
    res.writeHead(500).end('invalid smoke request');
  }
});

try {
  await new Promise((ok, fail) => gateway.once('error', fail).listen(0, '127.0.0.1', ok));
  const baseURL = `http://127.0.0.1:${gateway.address().port}/v1`;
  await mkdir(join(smokeDir, 'ai'));
  await mkdir(join(agentDir, 'agents'), { recursive: true });
  await mkdir(userDir);
  const deployed = join(dirname(app), 'pi-agent', 'extensions', 'subagent');
  const extensionDir = join(agentDir, 'extensions', 'subagent');
  await mkdir(extensionDir, { recursive: true });
  for (const name of ['index.ts', 'agents.ts', 'LICENSE']) {
    const file = join(deployed, name);
    const source = new URL(`./pi-agent/extensions/subagent/${name}`, import.meta.url);
    assert.deepEqual(await readFile(file), await readFile(source), file);
    await cp(file, join(extensionDir, name));
  }
  await writeFile(join(smokeDir, 'config.yaml'), `AI_PI_BIN: ${JSON.stringify(pi)}\n`);
  await writeFile(join(smokeDir, 'ai', 'smoke-subagent.yaml'), 'id: smoke-subagent\ntitle: 回环测试\nprompt: 请用 subagent 调用 summary\ntimeout: 20s\n');
  const hasSubagent = ({ tools }) => tools?.some(tool => tool.function.name === 'subagent') ?? false;
  for (const [setting, explicit, expected] of [['', '', MAIN], [SUB, '', SUB], [SUB, MAIN, MAIN], ['', '', MAIN]]) {
    requests = [];
    gatewayError = undefined;
    await writeFile(join(userDir, 'auth.json'), JSON.stringify({
      AI_BASE_URL: baseURL, AI_AUTH_KEY: 'loopback-test-only', AI_MODEL: MAIN, SUBAGENT_MODEL: setting,
    }), { mode: 0o600 });
    await writeFile(join(agentDir, 'agents', 'summary.md'), `---\nname: summary\ndescription: 回环测试\n${explicit ? `model: workflow-tool/${explicit}\n` : ''}---\n`);
    const { stdout, stderr } = await run(app, ['run', 'smoke-subagent', '--kind', 'ai', '--base-dir', smokeDir, '--allow-ai', '--json'], {
      env: { ...process.env, WORKFLOW_TOOL_USER_HOME: userDir }, timeout: 30_000,
    });
    if (gatewayError) throw gatewayError;
    assert.doesNotMatch(stdout + stderr, /failed to load extension|error loading extension/i);
    assert.deepEqual(requests.map(req => req.model), [MAIN, expected, MAIN]);
    assert.deepEqual(requests.map(hasSubagent), [true, false, true]);
    const lines = stdout.trim().split('\n').map(line => JSON.parse(line));
    assert.equal(lines.at(-1)?.success, true, stdout);
    assert.ok(lines.some(line => line.stream === 'ai-tool' && line.line.includes('child-ok')), stdout);
  }
} finally {
  gateway.close();
  await rm(smokeDir, { recursive: true, force: true });
}
```

对每种发布布局执行 `node "deploy/pi-subagent.smoke.mjs" "$appBinary" "$resolvedPi"`。`appBinary` 是该布局中的应用可执行文件。`resolvedPi` 取该布局现行优先级选中的绝对路径。显式 `AI_PI_BIN` 优先，其次是 `<BaseDir>/pi/pi`（Windows 为 `pi.exe`），最后取 `command -v pi` 的结果。若优先选中自报 `0.0.0` 的 standalone，直接验证该路径再用已知 1.6.0 npm CLI 做对照。每个用例预期恰有三个请求，只有父请求列出 `subagent`，子请求按用例命中目标模型，父会话结果为成功且含子工具输出。若 standalone 失败，保留完整 stdout、stderr 和退出码，并先明确该发布布局要使用的兼容 pi。

- [ ] **Step 5: 验证桌面与进程回收**。从两个 macOS 布局及 Windows 普通布局启动应用，在 Settings → Agent 保存并清空第二个模型。重开页面核对读回值，用 Tab 访问新字段并用键盘保存。用回环网关在收到子请求时暂缓响应，分别验证短 `timeout` 和界面「停止」。观察父子 pi 进程退出、请求连接关闭及终态为失败（超时）或取消，确认没有残留子进程。另在缺少扩展目录的临时 BaseDir 跑一轮普通问答，确认工具列表缺少 `subagent` 且任务成功。记录各平台实测结果。

## 计划自检记录（2026-12-01）

- 已将三份审查的交付、配置、绑定和测试问题对应到 Task 1–4。保留草稿的 `config.yaml` 同名回退及 `provider/ID` 支持。共享模型文件的生效边界由 Task 2 定义，操作说明由 Task 4 交付。
- 隔离目录中复跑真实 pi 1.6.0 loader 夹具，原版出现预期失败，fork 通过三档选模、守则、作用域和递归守卫断言。打包脚本通过双布局、重复部署和缺件检查。
- 临时 Go CLI 原型通过模型注册、最后一层 env、清空重写及工具错误标记回归。以该原型驱动 PATH 的 pi 1.6.0 和仓库 standalone，两者均通过回环请求断言。
- 正式构建、Wails 设置页往返、覆盖率及真实发布物的停止和超时验收由实现阶段执行。
