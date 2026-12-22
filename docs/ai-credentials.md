# 新设备 AI 凭据配置（DUCC → COMATE_CUSTOM_HEADER）

适用场景：在一台新设备上把 workflow-tool 的 AI 任务跑起来——从 DUCC 取到
`comate_custom_header` 凭据、放进环境变量、补齐相关配置。本文只讲凭据与配置；
获取代码与构建见 [CLAUDE.md](../CLAUDE.md)「关键命令」与 [deploy/README.md](../deploy/README.md)。

## 背景

- workflow-tool 的 AI 任务经内部 oneapi 网关执行，网关要求每个请求带
  `comate_custom_header` 请求头。值是 DUCC 签发给个人的凭据：一段 JSON 文本
  （身份与来源字段），**会轮换**。
- 凭据明文只放 `~/.zshrc` 的环境变量 `COMATE_CUSTOM_HEADER`；仓库根
  `config.yaml` 的 `AI_HEADERS` 只写 `${COMATE_CUSTOM_HEADER}` 引用（机制见
  [ai.md](ai.md)「运行机制」第 5 条），因此它不进 git。
- DUCC 登录后会把凭据快照写到本机 `~/.comate/.dush/state/` 下——这是新设备
  取值的正源。

## 安全红线

| 项 | 规则 |
|----|------|
| `COMATE_CUSTOM_HEADER` / `AI_AUTH_KEY` 明文 | 不打印、不回显、不写进仓库任何文件、不提交 |
| 核对方式 | 只输出字符数与 sha256 前 12 位：`printf %s "$V" \| shasum -a 256` |
| 相关本地文件 | `config.yaml`、`var-groups.yaml`、`~/.workflow-tool/auth.json`、`pi-agent/` 均不入库 |

## 1. 前置条件

1. 本机已安装 Comate（`~/.comate` 存在，`ducc` CLI 可用）。
2. 已在 DUCC（ducc/dush 终端或工作台）登录并至少开过一次会话——DUCC 登录后
   才会在本机写下凭据文件。

## 2. 从 DUCC 取值

位置：`~/.comate/.dush/state/*/dush-settings.yaml`

- state 目录名是哈希，可能多份并存：取 mtime 最新的那份。
- 结构节选（凭据值已略）：

  ```yaml
  llm-pi-ai:
    providers:
      baidu-oneapi:
        api: anthropic-messages
        baseURL: <内网 oneapi 网关地址>
        apiKeyEnv: DUCC_AUTH_TOKEN
        models:
          - id: GLM-5.3-Flash
          # …
        headers:
          comate_custom_header: <整段 JSON 凭据>
  ```

- 取 `headers.comate_custom_header:` 后面整段作为值。它可能带外层引号；若拿到
  的是被转义的字符串形态（以 `\"` 开头），先两次解析解开：
  `json.loads(json.loads('"' + body + '"'))`。
- 取值过程只报告 `len(value)` 与 `sha256(value)[:12]`，不打印值本身。
- Agent 本身就运行在 DUCC 会话里时，可改从进程环境变量
  `ANTHROPIC_CUSTOM_HEADERS` 提取（头列表格式 `comate_custom_header: {…}`，
  取该头的值段），两者应一致。
- **值会轮换**：这是 DUCC 下发的快照，长度不固定（几百字符）。凭据失效时回
  DUCC 开一次新会话让该文件刷新，再更新 `~/.zshrc`。从老设备拷贝
  dush-settings.yaml 是应急办法，同样只是快照。
- 这一节的 `baseURL` / `apiKeyEnv` / `models` 不只是背景：`auth.json` 的三字段
  就照它们补，见第 4 节。

## 3. 写入环境变量

在 `~/.zshrc` 追加（值用单引号包整段 JSON，过程中不回显）：

```sh
# workflow-tool AI 请求头（取自 DUCC，个人凭据，勿提交勿外传）
export COMATE_CUSTOM_HEADER='<dush-settings.yaml 里的整段 JSON>'
```

校验：

```sh
zsh -n ~/.zshrc    # 语法
zsh -lic 'printf %s "$COMATE_CUSTOM_HEADER" | shasum -a 256'
# 摘要与长度应和第 2 步记录的一致；旧终端要 source ~/.zshrc
```

## 4. workflow-tool 侧相关配置

| 位置 | 内容 |
|------|------|
| 仓库根 `config.yaml` | `AI_HEADERS: '{"comate_custom_header":"${COMATE_CUSTOM_HEADER}"}'`（本地文件，不入库） |
| `~/.workflow-tool/auth.json`（0600） | `AI_BASE_URL` / `AI_AUTH_KEY` / `AI_MODEL`，可选 `SUBAGENT_MODEL`；没配齐时照下小节从 DUCC 的配置补 |
| pi 可执行 | 解析顺序：config.yaml `AI_PI_BIN` > 应用目录 `pi/pi` > PATH，新设备需预装 |
| `pi-agent/` 资源目录 | 不在 git 里：从老设备整目录拷到应用目录同级，或按 [ai.md](ai.md)「子代理」一节重建 |

### auth.json 三字段没配时，照 DUCC 的配置补

dush-settings.yaml `baidu-oneapi` 一节（第 2 节的节选）里就有现成参考，这套对应关系本机核对过（网关主机、模型都对得上）：

| auth.json 字段 | DUCC 里的对应 | 怎么填 |
|------|------|------|
| `AI_BASE_URL` | `baseURL` | 同一网关的 OpenAI 兼容端点：`baseURL` 末尾加 `/v1`（如 `http://<host>:<port>` → `http://<host>:<port>/v1`） |
| `AI_AUTH_KEY` | `apiKeyEnv` 指定的环境变量（`DUCC_AUTH_TOKEN`）的值 | 值不落盘：`~/.comate` 里只存变量名，登录 shell 里也没有——去 DUCC 会话（ducc 终端等）的进程环境里取 `$DUCC_AUTH_TOKEN`，拿不到就用用户已有的网关密钥。同为凭据：不打印，只核对长度与 sha 前缀 |
| `AI_MODEL` | `models` 列表 | 任选一个（如 `GLM-5.3-Flash`）；`SUBAGENT_MODEL` 可另选子代理模型，不配则子代理随父会话模型 |

auth.json 可直接编辑（0600、原子写，每次运行重读），或在 GUI 设置页「Agent」分类填写；运行时它的非空值覆盖 `config.yaml` 同名键，必填三键缺一则构造早失败（详见 [ai.md](ai.md)「配置」一节）。

## 5. GUI 启动注意

- GUI 必须从已 `source` 过 `~/.zshrc` 的新终端启动；Dock/访达启动的进程读不到
  `~/.zshrc`（需要 Dock 启动时用 `launchctl setenv`（注销失效）或建 LaunchAgent）。
- 改完 `~/.zshrc` 后、重启 GUI 前，不要在 GUI 设置页保存全局配置。

## 6. 验证

配置齐后跑一个最小 AI 任务（任一 `ai/*.yaml` 任务，提示词给条简单指令）：

- 成功：回答正常返回，说明网关接受了该请求头。
- 报 `Failed to resolve provider "workflow-tool" header "comate_custom_header" ...`：
  `${VAR}` 取不到或值为空——确认新终端 / 新 GUI 进程环境里有该变量；仍失败则
  回第 2 步刷新 DUCC 凭据。
- 报鉴权 / 未授权类错误：值已轮换失效——回 DUCC 开新会话刷新，再更新
  `~/.zshrc`。

## 排障速查

| 现象 | 原因 | 处理 |
|------|------|------|
| 旧终端跑 AI 报 header 解析失败 | 终端没 source | `source ~/.zshrc` 或开新终端 |
| GUI 跑 AI 失败、CLI 正常 | GUI 进程读不到 `~/.zshrc` | 从终端启动 GUI 或 `launchctl setenv` |
| 凭据昨天还好今天失效 | DUCC 值轮换 | DUCC 开新会话刷新 dush-settings.yaml |
| 值复制出来解析报错 | 转义字符串形态 | 两次 `json.loads` 解开 |
| AI 任务能跑但 subagent / 资源源请求头缺失 | `pi-agent/` 未拷贝 | 见第 4 节最后一行 |
| 构造早失败，报缺 `AI_BASE_URL` / `AI_AUTH_KEY` / `AI_MODEL` | auth.json 没配齐 | 照第 4 节「auth.json 三字段」从 DUCC 的配置补 |
