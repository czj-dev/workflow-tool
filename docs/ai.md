# AI 任务定义指南

AI 任务（AI Task）是与动作、工作流并列的第三种可执行物。动作是「给定输入得到确定结果」，AI 任务是「说明意图，由 Agent 自行决定路径」：YAML 里不写命令，只写角色、任务正文、输入与运行约束，具体怎么做交给 pi——唯一 AI 运行器（[ADR-0008](adr/0008-pi-only-runner.md)）。在 `ai/` 目录下放一个 `.yaml` 文件即可新增一个 AI 任务，无需写代码。

AI 任务有三个入口：在界面上手动运行、作为工作流的一步（AI 步骤），或被调度定时运行。定义里没有任何时间字段——定时由调度承担（[ADR-0005](adr/0005-schedules-own-timing.md)），AI 任务只是调度的第三种目标。CLI 运行须显式 `--allow-ai` 放行，默认拒绝（`ai_blocked`）。

设计结论见 [ADR-0004](adr/0004-ai-task-independent.md)（AI 任务独立于动作）、[ADR-0005](adr/0005-schedules-own-timing.md)（调度是第三种目标）、[ADR-0007](adr/0007-unattended-ai-runs.md)（无人值守运行与守则）与 [ADR-0008](adr/0008-pi-only-runner.md)（pi 唯一运行器），术语见 [CONTEXT.md](../CONTEXT.md)。

## 完整字段参考

```yaml
id: ai-bug-analyze              # 必填，^[a-z0-9-]+$，ai/ 内唯一
title: 分析 bug 卡片             # 必填，侧栏/卡片/会话页显示文字
icon: hi:ai                     # 可选，hugeicons 图标 key 或 emoji，默认 hi:ai
color: violet                   # 可选，卡片氛围色：amber | green | cyan | blue | violet（不写按组序循环）
description: 简要说明            # 可选，UI 悬停提示

params:                         # 可选，输入参数（结构同动作的 params）
  - id: BUG_URL                 # 参数 ID，用于 ${BUG_URL} 引用；不能叫 prompt/system/resume
    label: iCafe 卡片链接        # 会话页里该参数 chip 的标签
    type: text                  # text | bool | select | path | file | textarea | list | arguments
    required: true
    default: ""                 # 可选，默认值本身是模板
    options: []                 # select 类型必填
    description: 可选说明

presets:                        # 可选，预设输入
  - name: 示例卡片
    description: 可选描述
    values: { BUG_URL: "https://example.com/card/1" }   # 键必须是已声明的参数或保留运行参数

system: |                       # 可选，模板：只写角色与纪律
  你是 bug 分析师，只基于取到的证据下结论。
prompt: |                       # 必须出现的键，模板；提示词由调用方给入时写 prompt: ""
  根据卡片 ${BUG_URL} 给出根因假设与验证命令。
timeout: 30m                    # 可选，Go duration，默认 30m
cwd: ${PROJ_DIR}                # 可选，模板，默认应用目录（可执行文件同级）
env:                            # 可选，值为模板
  KEY: value
skills: [speech-bug-analyzer]   # 可选，skill id，须存在于 skills/
```

## 字段详解

### id

- 格式：`^[a-z0-9-]+$`（小写字母、数字、连字符）
- `ai/` 内唯一，重复 id 的文件加载时报错
- 加载时扫描 `ai/*.yaml`，以文件内的 `id` 为准，文件名建议与之相同
- 与动作、工作流各自独立命名，重名时界面上互不影响，CLI 用 `--kind ai` 消歧。建议不要重名
- 同时用作手动运行的事件通道名：`ai:<id>:output` / `ai:<id>:done`

### title、icon、color、description

与动作相同：

- `title` 必填
- `icon` 可选，`hi:<key>`（key 见 `frontend/src/components/ActionIcon.tsx`）或 emoji / 文本；不写默认 `hi:ai`
- `color` 可选，卡片氛围色：`amber` / `green` / `cyan` / `blue` / `violet`；不写按分组显示序循环，非法值加载失败。见 [ADR-0003](adr/0003-ambient-color.md)
- `description` 可选：卡片悬停提示；任务从未运行时也用作卡片叙述区和会话页空态的说明文字

### params（输入参数）

结构、类型与校验与动作的 `params` 完全相同（类型说明见 [action.md](action.md) 的「params（参数表单）」），区别只在用法：

- 驱动的不是表单抽屉，而是会话页输入框上方的参数 chip
- `id` 必填、唯一，且不能是保留运行参数 `prompt` / `system` / `resume`
- `default` 本身是模板，可以引用其他参数（规则见「输入与模板」）
- `list` / `arguments` 的 `default` 与预设值同样须写成 JSON 字符串

参数值在模板里用 `${ID}` 引用，并作为同名环境变量进入 Agent 子进程。

### presets（预设）

结构与动作相同（`name`、可选 `description`、`values`）。多一条校验：`values` 的键必须是已声明的参数或保留运行参数，否则加载失败——预设里给出 `prompt` 就等于预设了一段提示词。

UI 行为与动作不同：AI 任务的预设只把值填进草稿，不直接起跑（见「界面」）。

### system

可选，模板。只写这个任务的角色与纪律；「无人可问、绝对路径、禁止异步续跑」这类环境约束由守则统一给出（见「无人值守守则」），不写在这里。运行时守则在前、`system` 在后，合成一份系统提示。

### prompt

必须出现的键，模板：

- 缺少 `prompt` 键 → 加载失败
- `prompt: ""`（或 `prompt:` 后留空）合法，表示提示词由调用方给入——会话页的输入框、预设或工作流步骤
- 运行时展开后为空 → 该次运行失败（「提示词为空（展开后无内容）」）

提示词完全由调用方给入的最小任务：

```yaml
id: demo-ask
title: 问 LLM
icon: hi:ai
description: 输入问题，LLM 流式回答；模型与端点由用户级 auth.json 三键（AI_BASE_URL / AI_AUTH_KEY / AI_MODEL，Settings → Agent 编辑）决定
presets:
  - name: 打招呼
    values: { prompt: 用一句话介绍你自己 }
prompt: ""          # 提示词由调用方给入（会话页输入框 / 预设）
timeout: 5m
```

### timeout

Go duration（`30s` / `5m` / `1h`），必须带单位，默认 `30m`。非法或非正值直接加载失败，不回落到默认值。超时后进程被终止、运行失败，提示可用 `resume` 续接该会话重跑。

### cwd

Agent 进程的工作目录，模板。不写或展开后为空 = 应用目录（可执行文件同级）；展开后必须存在且是目录，否则运行失败（「工作目录不存在或不是目录」）。

### env

键值对，值为模板。注入 Agent 子进程的环境变量，在任务自身的三层里优先级最高（见「运行机制」）。作为工作流步骤运行时，被 workflow / step `env` 的同名键覆盖。

### skills

绑定的 skill id 列表，须存在于 `skills/`，否则任务加载失败。运行时把源目录经 `--skill <dir>` 直传给 pi（零拷贝）——**不在 `prompt` / `system` 里拼接任何内容，也不复制文件**。

- **源目录**在应用目录下的 `skills/`，位置即作用域：`skills/<id>/` = project 级、`skills/user/<id>/` = user 级，两级合并为单一命名空间。子目录含 `SKILL.md` 才算一个 skill；id 须匹配 `^[a-z0-9-]+$`，跨级同名加载时报冲突
- **零拷贝**（[ADR-0008](adr/0008-pi-only-runner.md)）：argv 里 `--skill <源目录>` 按声明顺序直传，pi 直读源目录；历史上的复制同步机器（按 CLI 路由到 `.claude/skills` 等）已删除，`skills.synced.json` 不再读写，历史文件可手动删除
- 绑定报告以 `[skill]` 行出现在输出开头（如 `[skill] 绑定 1 个 skill（零拷贝直传）：speech-bug-analyzer`）
- 运行时源目录解析失败（加载后被移动或删除）= 该次运行失败——skill 是声明的依赖

## 保留运行参数

所有 AI 任务无需声明即接受三个运行参数：

| 参数 | 作用 | 在界面上 |
|------|------|----------|
| `prompt` | 替换定义里的 `prompt` 模板 | 会话页底部的输入框 |
| `system` | 替换定义里的 `system` 模板 | 会话页的「系统提示词」chip |
| `resume` | 会话 id。非空时以 `--session <id>` 续接该会话，空则新开会话 | 会话页的「续接会话」chip |

- 不能在 `params` 里声明同名参数（加载失败）
- `prompt` / `system`：键出现即整体替换定义里的模板，传空串也算替换；替换进来的值同样是模板，照常展开
- `resume`：首尾空白忽略，非空才生效
- 三者都不是「输入」：不参与参数查找，也不进入子进程的环境变量
- 预设与工作流步骤同样可以给出这三个键

## 预留字段

下面十个字段只在 schema 中约定了名字，暂未实现。写进 YAML 即加载失败：`字段 %q 已预留、暂未实现，请从任务定义中删除`。

| 字段 | 用途（规划中） |
|------|----------------|
| `model` | 指定模型 |
| `effort` | 推理投入档位 |
| `permission` | 权限级别（M1 起固定 bypass） |
| `budget` | 单次运行时长或费用上限 |
| `add_dir` | 额外可访问目录 |
| `cli` | 指定本任务 CLI |
| `tools` | 允许或禁用的工具集 |
| `mcp` | 额外 MCP 服务器 |
| `session` | 定义级会话策略 |
| `outputs` | 基线之外的结构化产出 |

## 输入与模板

模板语法与动作相同：`${VAR}`，由 `runner.Expand` 在运行时展开，每个模板只展开一遍。

| 位置 | 是否模板 |
|------|----------|
| 定义里的 `prompt` / `system` / `cwd` / `env` 的值 / `params[].default` | 是 |
| 传入的 `prompt` / `system`（会话页输入框、预设、工作流步骤） | 是，照常展开 |
| 传入的已声明参数值 | 否，原样使用 |

所以提示词输入框里写的 `${VAR}` 会被展开（如 `${CURRENT_DATE}` 变成当天日期，没有转义写法）；而在某个参数的 chip 里填 `${HOME}`，进到提示词里的就是字面量 `${HOME}`。

查找顺序（先命中先用）：

1. **本次输入**（已声明参数的终值）
2. **全局配置**（`config.yaml` 键值对，已并入 `auth.json` 的非空配置。`AI_AUTH_KEY` 与 `AI_HEADERS` 除外，见「运行机制」）
3. **内置变量**（`CURRENT_DATE` / `CURRENT_TIME` / `ADB_SERIAL`，见 [action.md](action.md) 的「内置变量」）
4. **环境变量**（应用进程自己的环境）

都没命中则保留 `${VAR}` 原样并记一条 warning。保留运行参数不在查找源里。

已声明参数的取值，优先级从高到低：

1. **本次传入**——键出现即算传入，空值也保留，不回落默认值
2. **定义里的 `default`**
3. **`config.yaml` 同名值**（已并入 `auth.json` 的非空配置）

- **默认值按声明顺序展开**：靠后的默认值引用靠前的参数时，拿到的是靠前的终值。

  ```yaml
  params:
    - id: ROOT
      default: ${HOME_DIR}/proj
    - id: OUT
      default: ${ROOT}/out      # → <HOME_DIR>/proj/out
  ```

  不要反向引用：靠前的默认值引用靠后的参数时，拿到的是对方未展开的模板原文。
- **必填检查在默认值展开之后**：`required` 参数的终值为空（或全是空白）→ 运行失败「缺少必填参数」
- **未声明的参数名直接报错**：传入 `params` 里没有的键 → 运行失败「未知参数」
- **提示词不能为空**：展开后为空 → 运行失败

以上都在进程启动前完成（`airun.Build`），失败时退出码为 -1，原因同时出现在输出区与会话页的失败提示里。手动运行与工作流 AI 步骤走的是同一份构造逻辑。

## 无人值守守则

AI 任务运行时没有人盯着，所以每次运行都带一份运行环境说明：应用目录下的 `ai-rules.md`。文件不存在或内容全是空白时用下面的内置默认；其他读取失败（如无权限）记一条 warning 后同样回落。每次运行前读取，改完即生效。

```markdown
# 无人值守守则

你运行在无人值守的 headless 进程里：没有人回答你的提问，也没有人替你确认操作。下面三条描述的是本次运行的环境，与你承担的角色无关。

1. 无人可问，自行决断。需要澄清或确认时不要提问、不要等待，按最可能的理解继续，并在结论中写明你做了哪些假设。
2. 进程退出即任务结束。禁止使用定时唤醒、循环调度和后台子代理等在本次调用结束后继续运行的机制。若有 subagent 工具，可派发子任务，等待它返回后再提交结论。
3. 一律使用绝对路径。脚本与命令用绝对路径调用，不依赖当前工作目录，也不要用切换目录代替绝对路径。
```

- 守则只描述运行环境，与任务承担的角色无关；角色与纪律写在任务的 `system` 里，不要各抄一份
- 运行时守则在前、`system` 在后，合成一份系统提示，经单个 `--append-system-prompt` 传给 pi
- 配套的固定 flag `--no-approve`：pi 没有审批机制，该 flag 让它忽略信任门控的项目本地配置与资源，无人值守运行不受阻也不新增审批机制（[ADR-0007](adr/0007-unattended-ai-runs.md) 的前提不变）。任务因此拥有与当前用户相同的权限，`cwd` 指向哪里要自己把关

- 自定义 `ai-rules.md` 按原文生效。如果文件仍要求所有工作在当前进程内完成，启用 `subagent` 前应调整该约束

## 配置（Agent）

Agent 的三项必填配置和可选的子代理模型都保存在**用户级** `auth.json` 中，随应用发布的文件无需包含这些配置。

| 键 | 说明 |
|----|------|
| `AI_BASE_URL` | OpenAI 兼容端点地址，含 `/v1` 路径（如 `https://oneapi.example.com:8000/v1`） |
| `AI_AUTH_KEY` | 端点密钥 |
| `AI_MODEL` | 模型名（如 `GLM-5.3-Flash`） |
| `SUBAGENT_MODEL` | 可选，`workflow-tool` provider 下的裸模型 ID，或 `provider/ID`。网关 ID 自带斜杠时写 `workflow-tool/<完整 ID>`。 |

- **存放**在 `~/.workflow-tool/auth.json`，JSON 对象的键名沿用上表。以 0600 权限原子写入（临时文件 + rename），根目录可用环境变量 `WORKFLOW_TOOL_USER_HOME` 覆盖。文件缺失视为配置全空，内容损坏则构造早失败
- **编辑**时在设置页「Agent」分类填写（密钥为密码框），保存即落盘；同一应用实例内的并发保存会串行读合并写，保留文件里的未知键，但未知键不返回前端，也不参与 AI 模板展开或运行环境注入。也可以直接编辑文件，每次运行都会重新读取
- **合并与回退**时，仅 `auth.json` 上表四个已知键的非空值覆盖 `config.yaml` 同名键。`config.yaml` 里的非空 Agent 配置会在每次运行时触发迁移提示（BuildWarning）。`SUBAGENT_MODEL` 在用户级留空时回退到 `config.yaml`，两处均为空时默认使用父会话模型。合并后缺少任一必填键则构造早失败（见「运行机制」#2）
- **`AI_PI_BIN`** 与 **`AI_HEADERS`**（自定义请求头）仍在 `config.yaml` 中配置
- **自定义请求头**（如网关要求的 `comate_custom_header`）不是 Agent 键：不迁往 `auth.json`，也不触发迁移提示。写在 `config.yaml` 的 `AI_HEADERS` 里（推荐），或资源源 `pi-agent/models.json` 的 `workflow-tool` provider 的 `headers` 下（随包发布的默认值），见「运行机制」第 5 条

## 运行机制

1. **构造**（`airun.Build`，进程启动前）：合并输入 → 展开 `prompt` / `system` / `cwd` / `env` → 校验 `cwd` → 读取守则 → pi 初始化 → 解析 skills 绑定。
2. **pi**：唯一 AI 运行器（[ADR-0008](adr/0008-pi-only-runner.md)）。可执行按 `config.yaml` 的 `AI_PI_BIN` > 应用目录 `pi/pi`（Windows `pi\\pi.exe`）> `PATH` 顺序解析，均未解析到则构造失败；`AI_BASE_URL` / `AI_AUTH_KEY` / `AI_MODEL` 三键（来源见「配置」一节）任一缺失同样构造早失败。每次运行时取当前配置（生效方式见文末）。
3. **argv**：固定 flag 在前，之后依次是 `--session <会话 id>`（`resume` 非空时）和 `--append-system-prompt <守则 + system>`（非空时）。任务 YAML 里不写任何 CLI flag。

   ```
   pi --mode json --offline --no-approve --session-dir <pi-sessions> \
      --no-skills [--skill <src> ...] --model workflow-tool/<AI_MODEL> \
      [--session <id>] [--append-system-prompt <text>]
   ```

4. **不经 shell**：系统提示是独立 argv，提示词写入子进程 stdin——多行、引号、`$` 零转义风险。
5. **hermetic**：应用目录下的 `pi-agent/` 是扩展、代理定义和外部 provider 配置的资源源目录，pi 通过每次运行独立创建的 `pi-agent/.run-*` 快照读取配置（用户自己的 `~/.pi` 不生效）。构造层把资源复制到运行快照，并在其中原子写入本次运行的 `models.json`，为 `workflow-tool` provider 注册 `AI_MODEL` 和可选的同 provider 子代理模型 ID，重复时只注册一次，同时保留资源源目录里的其他 provider 和根字段。运行结束后删除快照。外部 provider 的模型和凭据由 pi 自行解析。`apiKey` 只写 `${AI_AUTH_KEY}` 插值字面量，请求时 pi 从子进程环境变量解析。会话存 `pi-sessions/`（`--session-dir`），Unix 上每次构造都会将该目录权限设为 0700（包括已有目录）。子进程环境变量按继承的应用进程环境 < `config.yaml` 全部键（含从 `auth.json` 并入的配置）+ 已声明参数 < 任务 `env` 的顺序覆盖（作为工作流步骤时再叠 workflow `env` < step `env`）。pi 专用变量最后注入，其中 `SUBAGENT_MODEL` 使用构造层解析后的模型引用。保留运行参数不进入环境变量。`AI_AUTH_KEY` 只出现在子进程环境里，不进提示词模板的查找源（防泄漏）。

   **自定义请求头有两个来源**，两处的值都原样注入快照、由 pi 在请求时解析，同名（不分大小写）以 `AI_HEADERS` 为准：

   - `config.yaml` 的 `AI_HEADERS`：用户自己配置的请求头，名字和值都由配置指定（推荐写这里）
   - 资源源 `pi-agent/models.json` 的 `providers.workflow-tool.headers`（请求头名 → 字符串值）：随包发布的默认请求头

   `workflow-tool` provider 的 `baseUrl` / `api` / `apiKey` / `models` 每次运行都按当前配置重新生成，只有 `headers` 来自这两个来源。`AI_HEADERS` 的值是一个 JSON 对象的字符串（请求头名 → 值）：`config.yaml` 是扁平的键值表，整段写成一行时外层用单引号包住，条目多时用 YAML 折叠块。两种写法二选一：

   ```yaml
   # 一行写法：值里出现单引号时写两个（''）
   AI_HEADERS: '{"comate_custom_header":{"agentId":"ducc:user:${DUCC_ID}","source":"ducc"},"X-Client":"workflow-tool"}'

   # 多行写法：折叠块里 JSON 的双引号和反斜杠都照写
   AI_HEADERS: >-
     {
       "comate_custom_header": {"agentId": "ducc:user:${DUCC_ID}", "source": "ducc"},
       "X-Client": "workflow-tool"
     }
   ```

   - **值是 JSON 字符串时原样使用**，由 pi 在请求时解析，写法同 `apiKey`：
     - 字面量原样发送（`$$` 表示字面量 `$`，`$!` 表示字面量 `!`）
     - `$VAR` / `${VAR}` 取 pi 子进程的环境变量，可以内嵌在文本里（如 `token=${MY_TOKEN}`）。环境变量的构成与覆盖顺序见上：`config.yaml` 键、已声明参数、任务 `env`，作为工作流步骤时还有 workflow `env` 与 step `env`。变量不存在或为空都算取不到
     - 以 `!` 开头是 shell 命令：执行并取 stdout（超时 10 秒）。需要保密或每次都变的值走 `${VAR}` 或 `!command`，不把明文留在配置文件里
   - `${VAR}` 取不到时 pi 启动即失败、不发请求，报 `API key auth failed … Failed to resolve provider "workflow-tool" header "<请求头名>" from environment variable: <VAR>`——这是 pi 的通用文案，原因在请求头而不是密钥
   - `!command` 执行失败或没有输出时同理，报错同样以 `Failed to resolve` 开头并带请求头名
   - **值是对象、数组、数字、布尔时序列化成 JSON 文本当值**：`comate_custom_header` 这类值本身是 JSON 的请求头直接写对象。资源源 `models.json` 的 `headers` 只接受字符串，那里要先自己序列化，或整段放进环境变量后写 `${VAR}`
   - **`${VAR}` 不由 workflow-tool 展开**，内置变量因此取不到：要在值里用当天日期，先落成环境变量再引用——`config.yaml` 里写 `TODAY: ${CURRENT_DATE}`（或写在任务 `env` 里），请求头里引用 `${TODAY}`
   - **`AI_HEADERS` 不是变量**：它的值不参与 `config.yaml` 的引用解析，也不能被引用——别的配置值、动作或 AI 任务模板里写 `${AI_HEADERS}` 保留字面量并记 warning。它只供 AI 运行读取，不影响动作与工作流
   - **字符范围**：值里的字符须在 Latin-1 范围内（码点 ≤ U+00FF：`é` 可以，中文、emoji 不行），且不能含换行或 NUL；范围内的非 ASCII 字符按 UTF-8 字节发送。中文等需要先自行编码（如 Base64 或 URL 编码）
   - **构造早失败**（退出码 -1，发生在进程启动前，不留运行目录）的情形：`AI_HEADERS` 不是 JSON 对象、值为 `null`、请求头名不合法（只能是 HTTP token：字母、数字与 `` !#$%&'*+-.^_`|~ ``）、两个请求头名仅大小写不同、值含换行 / NUL / Latin-1 范围外的字符。报错以 `config.yaml AI_HEADERS` 开头并带请求头名。`!command` 的输出和 `${VAR}` 取到的值此时看不到，由 pi 在请求时校验
   - **不要写成 YAML 映射**（去掉外层引号、直接缩进写键值对）：`config.yaml` 的值只能是字符串，这样写会让整个 `config.yaml` 加载失败，而且目前没有任何报错——所有配置键一起失效，请求头也不会发出去。外层也尽量别用双引号：YAML 会先吃掉一层反斜杠转义
   - 没写 `AI_HEADERS`（或只有空白、空对象 `{}`）时只用资源源的 `headers`，行为与之前一致。资源源的 `headers` 不是对象、某个值不是字符串，或违反上面的请求头名 / 字符规则时同样构造早失败，报错以 `models.json providers.workflow-tool.headers` 开头

6. **超时**：任务自己的 `timeout`。超时终止进程，运行失败：「AI 运行超时（上限 …），进程已终止；可用 resume 续接该会话重跑」。
7. **退出码与失败判定**：pi 的模型层失败不产生非零退出码——exit 0 但流内 `stopReason` 为 error / aborted（或 agent 中止）判失败，ExitCode 记 -1、原因文案推到 stderr；进程自身错误（启动失败 / 超时 / 取消）优先于流内判定；构造阶段失败为 -1。流内失败以最后一条 assistant 消息为准：pi 自带的最多 3 次内部重试接住的瞬时错误（如连接被重置）不算失败，每次重试往 stderr 推一行 `[retry]` 提示；重试用尽、最后一条消息仍是 error 才判失败。失败那条消息的文本不计入 `text`（出错前已经流出去的半截正文界面上仍在，`[retry]` 行会注明它不计入结果）。

### 输出流

| stream | 内容 | 进入产出 |
|--------|------|----------|
| `ai` | 回复正文增量 | `text` |
| `ai-thinking` | 思考过程增量 | `thinking`（非空才有） |
| `ai-tool` | 工具调用对，JSON：`tool_use` 为 `{"id","name","input"}`，`tool_result` 为 `{"id","content","isError"}` | 否 |
| `stderr` | pi 的诊断输出与 Build 层警告（如 config.yaml 残留 `AI_CLI` 的提示），原样转发不解析；另有 pi 自动重试时推的 `[retry]` 提示行 | 否 |
| `stdout` | 只有运行开头的 `[skill]` 绑定报告行 | 否 |

### 产出

| key | 含义 | 出现条件 |
|-----|------|----------|
| `text` | 回复正文全文 | 有回复时 |
| `thinking` | 思考过程全文 | 非空时 |
| `session_id` | 会话 id，可填回 `resume` 续接 | pi 报出过会话 id 时（失败、超时也会保留） |
| `cost_usd` | 本次费用 | 收到 usage 读数时（`message_end` 收口；网关不报价格时为 0，属正常值） |
| `input_tokens` / `output_tokens` / `total_tokens` | token 用量 | 收到 usage 读数时（同上） |
| `exit_code` / `success` / `stdout` / `stderr` | 通用产出，同动作；`stdout` = `text`，`stderr` 恒为空串 | 总是（构造阶段失败时只有 `exit_code` 与 `success`） |

## 子代理

随包扩展位于可执行文件同级的 `pi-agent/extensions/subagent/`，由 pi 1.6.0 自动加载。复制普通二进制发布物时需带上该目录。macOS 应用包将它放在 `WorkflowTool.app/Contents/MacOS/` 下。旧发布物仍可运行 AI 任务，补上扩展目录后可在兼容的 pi 上使用 `subagent` 工具。

在 `<BaseDir>/pi-agent/agents/` 中写入一个或多个 Markdown 定义。扩展只从该目录派发，支持单次（single）、并行（parallel）和串联（chain）三种模式。定义的 `name` 和 `description` 必填。建议用 `tools` 列出所需工具，支持逗号分隔的字符串或 YAML 数组。

```markdown
---
name: summary
description: 总结输入文本
tools: [read]
---
把输入总结为三条事实。
```

串联派发时，任务文本中的 `{previous}` 会替换为上一步的输出。子代理优先使用定义中的 `model`，其次用设置页「Agent」的「子代理模型」（含 `config.yaml` 同名回退），最后继承父会话当前模型。定义中的 `model` 按 pi 原生模型引用解析，例如 `workflow-tool/GLM-5.3-Flash`，对应模型须已在 pi 的模型池中。

父会话等待整次工具调用返回后继续。子代理与父会话使用同一个本次运行的 agent 快照，追加的系统提示由本次运行的守则和代理定义正文组成。父任务的 `system` 和显式绑定的 skills 仅作用于父会话。`--no-session` 关闭子会话落盘，`--offline --no-approve --no-skills` 保持无人值守启动约定。随包扩展在子进程中跳过 `subagent` 注册。失败会反映在工具结果中，父会话可继续处理。子代理拥有运行用户的系统权限，代理定义和工作目录应由部署方管理。

每次 AI 运行使用独立的 `pi-agent/.run-*` 快照和 `models.json`。运行之间不会因改写模型配置而互相覆盖，运行结束后快照会被清理。

## 界面

**侧栏「AI 任务」分组**：紫色，仅在有任务或加载错误时出现，列出最常用的 3 个任务和「全部 AI 任务」入口；加载失败的文件以告警形式列在分组里。单击任务进入它的会话页——这一轮正在运行或刚跑完时回到这一轮，否则是空会话页。

**AI 任务网格**（「全部 AI 任务」）：卡片是双态卡，与动作卡同一套交互。

- 紧凑态：图标、标题、一行描述和「运行」（运行中显示「运行中 ▸」）；有调度时多一行定时摘要（cron 句子，多条时标出条数）
- 展开态：叙述区（最近一次运行的时间戳与提示词摘要，取自运行记录；从未运行时是描述；运行中显示实时读数）、该任务所属调度的投影、功能行（预设 chip、定时、编辑配置、对话、运行）
- **运行**：按草稿当前的值在后台直接起跑，不切换视图。输入未就绪（提示词为空、必填参数未填、`list` / `arguments` 格式非法）时改为打开会话页；任务已在运行则不动；任务正被某个工作流的 AI 步骤占用时改为跳到那个工作流
- **预设 chip**：把预设的值并入草稿后打开会话页，不直接起跑——AI 任务的提示词多半还要改，这点与动作不同
- 任务运行中时单击卡身回到会话页；如果是调度发起的运行（前端没有它的输出捕获），去那条运行的详情实时跟踪

**调度投影**：同一任务可被多条调度以不同节奏、不同输入运行。展开态里每条指向该任务的调度占一行——cron 句子、启停、最近结果；点行身编辑这条调度，点最近结果进运行详情；上次到点被跳过时在行尾标出。

**定时**：功能行里的「定时」打开调度编辑器新建一条调度，目标锁定为该任务（种类与任务都不可改）。编辑器的用法见「调度」。

**会话页**：

- 底部输入框绑定保留运行参数 `prompt`。⌘/Ctrl+Enter 发送，Shift+Enter 换行；输入未就绪（提示词为空、必填参数未填、`list` / `arguments` 格式非法）时「发送」置灰
- 输入框上方是参数 chip：「续接会话」（`resume`）、「系统提示词」（`system`），以及每个已声明的参数一个。点开修改；「续接会话」有值时可用右侧的 × 清除回新会话
- 预设把值填进输入框与 chip，不直接运行
- 右上角「运行记录」打开这个任务的运行记录抽屉（见 [runs.md](runs.md)）：历次运行，不论是谁发起的（会话页、网格卡、调度），跨重启保留，由后端的保留策略管理。点一条即把它的会话 id 回填到「续接会话」并进入运行详情查看那一轮的过程；回填不随退出运行详情而撤回，下一次发送就接着那个会话
- 运行失败或有诊断输出时，回答下方显示诊断块（失败原因与 stderr）
- 单击标题进入该任务的 YAML 编辑器；运行中可「停止」

**草稿**：输入框与 chip 里的当前值叫草稿，只在内存里，重启应用后回到初始值。已声明参数的初值取定义里的 `default`，没有则取 `config.yaml` 同名值；`prompt` / `system` 的初值是定义里的模板原文。预设与本次修改叠加在初值上面，改回初值即视为未修改。发送时 `prompt` 与 `system` 总是发送，`resume` 仅非空时发送，已声明参数只有改过的才发送——没改的交给后端取定义默认值并展开其中的模板。

使用留痕与动作同一套，独立记在 `ai-usage`。新增任务只能新建 YAML 文件（生效方式见文末）；界面上可以编辑已有任务的 YAML，暂无「存为预设」入口，预设直接写在 YAML 里。

AI 运行每次都留一条运行记录（输入、产出、注入的守则全文）与一份运行日志，格式与保留策略见 [runs.md](runs.md)。

## 工作流 AI 步骤

工作流用 `ai:` 调用一个 AI 任务，这是把多个 AI 任务彼此组合的途径：

```yaml
id: analyze-and-summarize
title: 分析并汇总 bug 卡片
params:
  - id: BUG_URL
    label: 卡片链接
    type: text
    required: true
steps:
  - id: analyze
    name: 分析卡片
    ai: ai-bug-analyze
    params:
      BUG_URL: ${{ params.BUG_URL }}

  - id: summarize
    name: 压缩成三行结论
    if: steps.analyze.outputs.success == 'true'
    ai: demo-ask
    params:
      prompt: |
        把下面的报告压缩成三行结论：
        ${{ steps.analyze.outputs.text }}
```

- `ai` 与 `action` / `run` / `sleep` **四选一互斥**，值是 `ai/` 里的任务 id
- `params`（可选）是这一次运行的输入：键必须是任务已声明的参数或保留运行参数，值只做 `${{ }}` 替换。引用工作流参数或上游产出一律写 `${{ ... }}`——`${VAR}` 在这里不展开，会原样成为输入值
- 工作流级 `params` 不会自动传给 AI 步骤，需要什么就在步骤 `params` 里显式写出
- `if` / `retry` / `continue_on_error` 同样适用；超时用任务自己的 `timeout`（step 的 `timeout` 只对 `run` 步骤有效）
- workflow 与 step 的 `env` 进入 Agent 子进程，覆盖任务 `env` 的同名键
- 引用了不存在的任务 id：加载时不报错，执行到该步骤时失败

产出见上表，写在 `steps.<id>.outputs` 下，供后续步骤用 `${{ steps.<id>.outputs.<key> }}` 或 `if` 引用；构造阶段失败的退出码是 `-1`。在工作流视图里，AI 步骤的卡片以工序段面板呈现（思考 / 工具调用 / 回答，与会话页同一套渲染），stdout / stderr 诊断行另起一块——AI 步骤不发 `ai:<id>:*` 事件，输出带步骤归属走 `workflow:<wf-id>:output`，也一并落进所属工作流那一次运行的日志。AI 步骤本身不单独留运行记录。

含 AI 步骤的工作流在 CLI 里同样默认拒绝（`ai_blocked`），显式加 `--allow-ai` 才能运行（见下文）。

## 目标锁与冲突

同一任务同一时刻只允许一个运行，不论来自手动运行、调度还是工作流步骤（[ADR-0006](adr/0006-process-and-mutex-model.md)）。这把锁是落盘的，跨进程成立：应用内的运行、独立执行器、从 shell 发起的 `workflow-tool run` 对同一个任务互斥。撞上不等待：

| 场景 | 结果 |
|------|------|
| 任务已在运行，在会话页或从前台点运行 | 拒绝：「AI 任务 "…" 正在运行」，界面回到该任务的会话页 |
| 在运行详情点「续跑」撞上正在运行的任务 | 拒绝：「AI 任务 "…" 正在运行」，这次运行根本没有开始、不留记录——续跑是手动运行，不排进调度 |
| 任务已被别处的运行占着（多半是调度发起的），在网格卡上点运行 | 拒绝，并直接去那条运行的详情实时跟踪——调度发起的运行没有会话页可回，不能让这一下点击毫无反应 |
| 工作流的 AI 步骤撞上正在运行的任务 | 步骤立即失败：「AI 任务 "…" 正在运行，步骤不等待」，工作流随之中断，除非该步骤设了 `continue_on_error` |
| 调度到点撞上正在运行的任务 | **跳过**：不排队、不算失败，留一条 `skipped` 的运行记录并注明原因；不覆盖该任务上一次真实运行的结果，调度卡上单独标出「上次到点已跳过」 |
| 调度卡上点「立即运行」撞上正在运行的任务 | 返回错误：「AI 任务 "…" 已在运行，已跳过」 |
| 工作流被取消，或对该任务点「停止」 | 该 AI 步骤的进程被终止 |

## 调度

`schedules.yaml` 里的一条调度用 `ai:` 指向一个 AI 任务，时间规则、启停与参数覆盖都写在调度上（完整用法见各目标文档与 [runs.md](runs.md)）：

```yaml
schedules:
  - id: nightly-verify
    name: 夜间协议验证
    enabled: true
    cron: "0 2 * * *"
    ai: xdzs-verify-fix
    params:
      CASE_INPUT: '{"header":{"namespace":"iov_nlu"}}'
      prompt: |
        只分析崩溃线程，卡片：${CASE_INPUT}
```

- 目标键 `action` / `workflow` / `ai` 三选一；`ai` 的值须是 `ai/` 下已加载的任务 id，否则这条调度加载时报错
- `params` 是这个任务的输入，**保存时按目标校验**：键必须是任务已声明的参数或保留运行参数 `prompt` / `system` / `resume`——未声明的键直接报错（拼错参数名不会静默落空）；值必须是标量或 JSON 字符串，不能是对象（动作的 `$literal` 在这里不适用）
- 键出现即算传入：给了 `prompt` 就整体替换任务里的提示词模板（替换进来的值同样是模板，照常展开）；没给的参数由任务取默认值
- 调度编辑器里 AI 目标的参数区是结构化输入（每个已声明参数一个框，外加 `prompt` / `system` 两个多行框），不是 JSON 文本框；留空 = 不传
- 到点后与其他目标一样留运行记录（`origin: schedule`），撞上运行中的任务则跳过（见上表）。所有 AI 运行无审批门控（pi `--no-approve`，[ADR-0007](adr/0007-unattended-ai-runs.md)），所以一条指向 AI 任务的调度等同于定时执行有当前用户权限的代码
- 调度运行没有交互通道：任务的 `cwd` 指向哪里、`prompt` 让它做什么，要在定义里把好关
- 调度发起的运行一开始，任务卡就进入运行态（最近结果变为「运行中」并连着运行记录）；此时点卡身去那条运行的详情跟踪。动作与工作流的调度同理，参数校验规则见各自的文档
- **调度到点与「立即运行」不跑在应用进程里**，而是交给独立执行器：应用退出后它照常跑完，重启后应用按心跳认领它（见 [runs.md](runs.md)「进程模型」）。手动运行仍留在应用进程内
- 应用没在运行时溜走的到点留一条 `missed` 记录；调度写了 `catch_up: true` 时，应用恢复后为最近一个错过的时刻补跑一次（见 [runs.md](runs.md)「错过与补跑」）
- 一次 AI 运行结束后只要留下了会话 id，运行详情里有「续跑」：以同一份输入加 `resume: <session_id>` 发起一次新的手动运行

## CLI

CLI（`workflow-tool list` / `describe` / `run`）：

- `list`：AI 任务以 `kind: "ai"` 列出
- `describe <id> --kind ai`：输出 `id`、`kind`、`params`、`presets`（为空时省略）、`prompt`（总是输出）、`system`（为空时省略）和 `reservedRunParams`
- `run <id>`：**默认拒绝**运行 AI 任务，结果 `ai_blocked`，退出码 2——「AI 任务 "…" 不能在 CLI 里运行（用 GUI 跑，或加 --allow-ai 放行）」
- `run <workflow>`：工作流含 AI 步骤时同样 `ai_blocked`
- 加 `--allow-ai` 即放行：`run <id> --kind ai --allow-ai`、含 AI 步骤的 workflow 都能跑。放行是显式的，因为 AI 运行无审批门控（pi `--no-approve`）、没有交互通道——从 shell 发起它等同于定时执行有当前用户权限的代码
- CLI 与 GUI 读取同一份 Agent 配置 `~/.workflow-tool/auth.json`，包括可选的子代理模型。`--base-dir` 只改 BaseDir（目标 YAML 和 `pi-agent/` 所在的根目录）。通过 `WORKFLOW_TOOL_USER_HOME` 可另指定用户级配置目录
- CLI 运行同样占目标锁：任务正被应用或执行器占着时返回 `target_locked`，不并发跑

id 与动作、工作流重名时加 `--kind ai`。完整用法见 [internal/cli/SKILL.md](../internal/cli/SKILL.md)。

## 事件

手动运行（会话页、网格卡片）发出的事件，形状与排序协议和动作的 `action:<id>:*` 完全相同：

| 事件 | payload |
|------|---------|
| `ai:<id>:output` | `{stream, line, seq}` |
| `ai:<id>:done` | `{exitCode, err, duration, seq, readout?}` |

- `stream` 取值见「输出流」
- `readout` 是终点读数，有才带：`{durationMs, sessionId?, costUsd?, inputTokens?, outputTokens?}`
- `seq` 每次运行从 1 递增且唯一；Wails 事件到达顺序无保证，前端按递增 `seq` 还原输出顺序。`done` 独占一个 `seq`，在 output 号段里是一个永久的洞，消费侧要跨过它
- 工作流 AI 步骤不发 `ai:<id>:*`，输出走 `workflow:<wf-id>:output`（带 `step` 归属）

契约定义在 `internal/api/events.go`。

## 校验规则

加载时由 `ai.Parse` → `ai.Validate` 校验（严格解析），不合法的文件被跳过并记录错误，错误显示在侧栏 AI 任务分组与网格的告警里：

- 根节点必须是 mapping；内容为空报错
- 顶层键只允许上面 13 个字段：未知键报「未知字段」（提示里列出全部合法键），预留字段报「已预留、暂未实现」。`params` / `presets` 条目内的未知键同样报错
- `id` 必须匹配 `^[a-z0-9-]+$`，`ai/` 内不可重复
- `title` 必填
- `color` 只允许 `amber` / `green` / `cyan` / `blue` / `violet`
- `prompt` 键必须出现
- `timeout` 必须是大于 0 的 Go duration
- `params[].id` 必填、唯一，不能是 `prompt` / `system` / `resume`
- `params[].type` 只允许 `text` / `bool` / `select` / `path` / `file` / `textarea` / `list` / `arguments`；`select` 必须提供 `options`；`list` / `arguments` 的 `default` 须是 JSON 字符串
- `presets[].values` 的键必须是已声明的参数或保留运行参数；`list` / `arguments` 的预设值须是 JSON 字符串
- `skills` 里的 id 必须匹配 `^[a-z0-9-]+$` 且存在于 `skills/`
- `ai/` 目录不存在时视为没有任务，不算错误

## 从 command.llm 迁移

AI 任务曾是动作的第四种执行形态 `command.llm`，现已整体独立到 `ai/`，`command.llm` 不再被识别：

| 旧（`actions/*.yaml` 的 `command.llm`） | 新（`ai/*.yaml`） |
|---|---|
| `command.llm.system: ROLE`，模板放在 `params[ROLE].default` 里 | 模板直接写在顶层 `system` |
| `command.llm.prompt: TASK`，模板放在 `params[TASK].default` 里 | 模板直接写在顶层 `prompt`；提示词由调用方给入时写 `prompt: ""` |
| 续接会话靠自定义参数与手写 flag | 保留运行参数 `resume`，运行时转成 `--session` |
| `command.cwd` / `command.timeout` / `command.env` / `command.llm.skills` | 顶层 `cwd` / `timeout` / `env` / `skills` |
| `timeout` 默认 `60s` | 默认 `30m` |
| `config.yaml` 的 `LLM_CLI` | 用户级 auth.json 的 `AI_BASE_URL` / `AI_AUTH_KEY` / `AI_MODEL` 三键（`AI_PI_BIN` 留 config.yaml） |
| 视图 `llm-grid` / `llm-chat` | `ai-grid` / `ai-chat`（另有 `ai-edit`） |
| 输出流 `llm` / `llm-thinking` / `llm-tool` | `ai` / `ai-thinking` / `ai-tool` |
| 本地存储 `llm-usage` / `llm-history:<id>` | `ai-usage`；历次运行的记录改由后端的运行记录承担（`runs/`，见 [runs.md](runs.md)），不再存在浏览器里 |
| CLI 结果 `llm_blocked` | `ai_blocked` |

- 旧 `system` 里与守则重复的环境约束（无人可问、绝对路径、禁止异步续跑）可以删掉，守则统一提供
- `prompt` 不再要求是已声明的参数：没有动态输入的任务可以不写 `params`
- 留在 `actions/` 里的 `command.llm` 文件加载时报通用的「command 必须指定 run/script/adb 之一」——按上表搬到 `ai/`

## 生效方式

- 新增任务：在 `ai/` 新建 YAML 后**重启 exe** 生效（启动时扫描 `ai/*.yaml`）；之后在编辑器里保存任意动作或 AI 任务的 YAML 也会触发重扫
- 修改任务：用内置 YAML 编辑器保存即重载（校验失败不写盘，`id` 不可改）；直接改文件则等重扫或重启生效
- 设置页「Agent」分类保存的配置（`~/.workflow-tool/auth.json`）会在下一次运行读取。也可以直接编辑该文件
- `config.yaml`（含 `AI_PI_BIN`、`AI_HEADERS`）：在侧栏「配置」分组的「全局配置」页里保存即生效；直接改文件需重启
- `ai-rules.md` 每次运行前读取，改完即生效
- `pi-agent/models.json` 里 `workflow-tool` provider 的 `headers`：每次运行随快照读取，改完即生效

## 相关文档

- [Action 动作定义指南](action.md) — `params` / `presets` 的完整规则、`${VAR}` 与内置变量
- [Workflow 工作流定义指南](workflow.md) — AI 步骤所在的编排层
- [运行记录与应用日志](runs.md) — AI 运行留下的记录与日志、调度最近结果
- [ADR-0004 AI 任务脱离动作体系](adr/0004-ai-task-independent.md)
- [ADR-0007 无人值守的 AI 运行](adr/0007-unattended-ai-runs.md)
- [ADR-0008 pi 唯一运行器](adr/0008-pi-only-runner.md)
