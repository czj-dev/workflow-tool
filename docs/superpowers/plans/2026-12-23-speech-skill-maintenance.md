# Speech 技能巡检 Prompt 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 默认巡检 Speech 仓库内的 `speech-bug-analyzer`，用修复提交及关联知识、指纹、链路判断哪些条件需要修订，哪些知识可以废弃。

**Architecture:** 只修改 `ai/ai-skill-maintain.yaml` 的参数默认值与角色/流程约束，不改任务 schema、运行器或调度。只允许写回默认 analyzer 的指定文档；知识变更走 schema 2 的 `update-knowledge` 或 `deprecate-knowledge` 提案，保留原因与修复提交证据。

**Tech Stack:** YAML AI 任务定义、Go `internal/ai` 解析校验、Speech `kb.py` 命令行校验。

## Global Constraints

- 业务代码只读；仅默认技能下指定的已跟踪文档可按 `WRITE_MODE` 和安全前置条件写回。非默认目录只交付产物。
- 知识库不直接修改、不物理删除、不合入；只生成并校验提案草稿。
- 事实与修复关系须由 pin 住的提交、源码前后差异以及关联知识/指纹/链路共同支持；不成立时只报告，不提案。
- 不提交或推送任何仓库。

---

### Task 1: 修正默认目标与安全边界

**Files:**
- Modify: `ai/ai-skill-maintain.yaml`

- [x] 将 `ANALYZER_DIR` 默认值改为 `${XDZS_SPEECH_DIR}/.claude/skills/speech-bug-analyzer`。
- [x] 限定默认 analyzer 文档白名单；`xdzs-speech-patterns` 仍只生成补丁。
- [x] 在独立临时副本记录基线，不假设技能目录内含 `.git`。补丁以 Speech 根目录为基准，写回前核实工作区、索引与基线。
- [x] 检查默认路径、外部副本及隔离失败的处理。非默认路径不写回；缺少必需输入即停止。
- [x] 验证 YAML 可解析、AI task schema 通过，并检查 diff 仅涉及目标任务定义与本计划文件。

### Task 2: 增加修复知识印证与废弃提案规则

**Files:**
- Modify: `ai/ai-skill-maintain.yaml`

- [x] 核对修复提交的父版本、修复版本和目标提交 `C`，关联知识、`fixed_in`、指纹、节点与链路。锚点命中或缺失都不能单独判定知识过期。
- [x] 部分过期时提 `update-knowledge`，只改失效条件；整条失效时提 `deprecate-knowledge`，保留审计历史。证据不足列人工待办。
- [x] 仅新建 schema 2 提案并逐份运行 `check-proposal`。废弃须有 `reason`，确有替代才填 `superseded_by`；不删除既有提案或知识。
- [x] 报告列出知识 ID、完整修复 `commitId`、证据、修改或废弃原因和校验结果，区分格式合格与评审生效。

### Task 3: 整体 Review 与验证

**Files:**
- Modify: `ai/ai-skill-maintain.yaml`（如 review 发现明确问题）

- [x] 检查增量窗口与水位仅在评估、校验及按模式完成后推进；路径、命令失败和证据不足均有明确停止或降级路径。
- [x] 检查 patterns 仍只输出补丁，analyzer 默认嵌入 Speech 仓库，写回限制在技能目录。
- [x] 运行 `go test ./internal/ai ./internal/airun -count=1`、覆盖真实参数展开的 overlay 测试、YAML 解析及 `git diff --check`；隔离合成 update/deprecate 草稿通过 `check-proposal`，未创建或合入真实提案。
- [x] 使用 code-reviewer 复核最终 diff；无确认缺陷。独立复核未执行端到端巡检或应用补丁，运行时遵循性仍待真实任务验证。
