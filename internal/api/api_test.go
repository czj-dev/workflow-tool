package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workflow-tool/internal/registry"
	"workflow-tool/internal/workflow"
)

// newWorkflowSvc 建一个只含 workflows 目录的 service，写入给定 yaml 内容。
func newWorkflowSvc(t *testing.T, yamlText string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	wd := filepath.Join(dir, "workflows")
	if err := os.Mkdir(wd, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wd, "w.yaml"), []byte(yamlText), 0644); err != nil {
		t.Fatal(err)
	}
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	svc := New(registry.Load(ad, dir), workflow.Load(wd), dir,
		filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	return svc, dir
}

func TestListWorkflowsIncludesParamsAndSteps(t *testing.T) {
	svc, _ := newWorkflowSvc(t, `id: w
title: W
params:
  - id: TARGET
    label: 目标
    type: select
    options: [a, b]
steps:
  - action: some-action
  - sleep: 5
  - run: echo hi
  - ai: demo-ask
`)
	res := svc.ListWorkflows()
	if len(res.Workflows) != 1 {
		t.Fatalf("期望 1 个 workflow，got %d（errors=%v）", len(res.Workflows), res.Errors)
	}
	w := res.Workflows[0]
	if len(w.Params) != 1 || w.Params[0].ID != "TARGET" {
		t.Fatalf("params 未带回：%+v", w.Params)
	}
	want := []WorkflowStepInfo{
		{Kind: "action", Label: "some-action"},
		{Kind: "sleep", Label: "5s"},
		{Kind: "run", Label: "echo hi"},
		{Kind: "ai", Label: "demo-ask"},
	}
	if len(w.Steps) != len(want) {
		t.Fatalf("steps 数量不符：%+v", w.Steps)
	}
	for i, e := range want {
		if w.Steps[i] != e {
			t.Fatalf("steps[%d] = %+v，期望 %+v", i, w.Steps[i], e)
		}
	}
}

func TestGetWorkflowYamlReturnsRawWithComments(t *testing.T) {
	svc, _ := newWorkflowSvc(t, "# 注释\nid: w\ntitle: W\nsteps:\n  - sleep: 1\n")
	got, err := svc.GetWorkflowYaml("w")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "# 注释") {
		t.Fatalf("应保留注释原文，got %q", got)
	}
}

func TestSetWorkflowYamlValidWritesAndReloads(t *testing.T) {
	svc, _ := newWorkflowSvc(t, "id: w\ntitle: W\nsteps:\n  - sleep: 1\n")
	res, err := svc.SetWorkflowYaml("w", "id: w\ntitle: 改名\nsteps:\n  - sleep: 2\n")
	if err != nil {
		t.Fatal(err)
	}
	if res.Workflows[0].Title != "改名" {
		t.Fatalf("重载后应见新标题，got %+v", res.Workflows[0])
	}
	persisted, _ := svc.GetWorkflowYaml("w")
	if !strings.Contains(persisted, "改名") {
		t.Fatalf("应落盘，got %q", persisted)
	}
}

func TestSetWorkflowYamlRejectsBadInput(t *testing.T) {
	orig := "id: w\ntitle: W\nsteps:\n  - sleep: 1\n"
	cases := map[string]string{
		"非法 yaml":       "id: w\n  : : :\n",
		"校验失败（无 steps）": "id: w\ntitle: W\n",
		"改 id":          "id: other\ntitle: W\nsteps:\n  - sleep: 1\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			svc, _ := newWorkflowSvc(t, orig)
			if _, err := svc.SetWorkflowYaml("w", text); err == nil {
				t.Fatal("应报错")
			}
			got, _ := svc.GetWorkflowYaml("w")
			if got != orig {
				t.Fatalf("被拒时不该写盘，got %q", got)
			}
		})
	}
}

func TestRunActionMergesGlobalAndParams(t *testing.T) {
	// 全局 OUTPUT_DIR + 参数 NAME；参数应覆盖同名全局
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	fragPath := filepath.Join(dir, "fragments.yaml")
	registry.SaveGlobal(cfgPath, map[string]string{"OUTPUT_DIR": "D:/pages", "NAME": "global-name"})

	reg := registry.Load(dir, dir) // 空动作，仅用于占位
	svc := New(reg, nil, dir, cfgPath, fragPath)

	// 直接测 merge 逻辑（不实际 exec）
	merged := svc.mergeGlobalAndParams(context.Background(), map[string]any{"NAME": "param-name"})
	if merged["OUTPUT_DIR"] != "D:/pages" {
		t.Fatalf("全局未合并: %+v", merged)
	}
	if merged["NAME"] != "param-name" {
		t.Fatalf("参数应覆盖全局: %+v", merged)
	}
}

// TestMergeGlobalAndParamsSkipsConfigValueVerbatim 值不是 ${VAR} 模板的键（AI_HEADERS）
// 不进动作 / 工作流的变量层：既不被展开，也不会在之后的 ExpandParams 里因为它的
// ${VAR} 报「未定义」。密钥键照旧是查找源——动作的 config 值引用 ${AI_AUTH_KEY} 的
// 既有用法不受影响。
func TestMergeGlobalAndParamsSkipsConfigValueVerbatim(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	fragPath := filepath.Join(dir, "fragments.yaml")
	registry.SaveGlobal(cfgPath, map[string]string{
		"AI_HEADERS":  `{"X-Env":"${HEADER_TOKEN}","X-Id":"${DUCC_ID}"}`,
		"DUCC_ID":     "demo",
		"DOCS":        "/Users/v/docs",
		"OUTPUT_DIR":  "${DOCS}/pages",
		"AI_AUTH_KEY": "k-test-not-a-real-key",
		"API_TOKEN":   "Bearer ${AI_AUTH_KEY}",
	})
	svc := New(registry.Load(dir, dir), nil, dir, cfgPath, fragPath)

	merged := svc.mergeGlobalAndParams(context.Background(), map[string]any{"NAME": "param-name"})
	if _, ok := merged["AI_HEADERS"]; ok {
		t.Fatalf("AI_HEADERS 不是变量，不应进变量层: %+v", merged)
	}
	if merged["OUTPUT_DIR"] != "/Users/v/docs/pages" || merged["DUCC_ID"] != "demo" {
		t.Fatalf("其余 config 键应照常解到终值: %+v", merged)
	}
	if merged["API_TOKEN"] != "Bearer k-test-not-a-real-key" {
		t.Fatalf("密钥键应照旧可供 config 值引用: %+v", merged["API_TOKEN"])
	}
	if merged["NAME"] != "param-name" {
		t.Fatalf("参数应覆盖全局: %+v", merged)
	}
	// 原值仍在 config 快照里：AI 运行从那里读（airun.Options.Global = GetGlobalConfig）
	if svc.GetGlobalConfig()["AI_HEADERS"] != `{"X-Env":"${HEADER_TOKEN}","X-Id":"${DUCC_ID}"}` {
		t.Fatalf("config 快照里的 AI_HEADERS 应是原值: %+v", svc.GetGlobalConfig())
	}
}

func TestGetAndSetGlobalConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	fragPath := filepath.Join(dir, "fragments.yaml")
	svc := New(registry.Load(dir, dir), nil, dir, cfgPath, fragPath)

	if err := svc.SetGlobalConfig(map[string]string{"OUTPUT_DIR": "D:/new"}); err != nil {
		t.Fatal(err)
	}
	got := svc.GetGlobalConfig()
	if got["OUTPUT_DIR"] != "D:/new" {
		t.Fatalf("Get 与 Set 不一致: %+v", got)
	}
	// 确认落盘
	persisted, _ := registry.LoadGlobal(cfgPath)
	if persisted["OUTPUT_DIR"] != "D:/new" {
		t.Fatalf("未写回文件: %+v", persisted)
	}
}

func TestListActionsIncludesParamsAndPresets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(`id: a
title: A
params:
  - id: URL
    label: 网址
    type: text
    required: true
presets:
  - name: 首页
    values: { URL: https://example.com }
command:
  run: echo ${URL}
`), 0644)

	svc := New(registry.Load(dir, dir), nil, dir, cfgPath, filepath.Join(dir, "fragments.yaml"))
	res := svc.ListActions()
	if len(res.Actions) != 1 {
		t.Fatalf("want 1 action, got %d", len(res.Actions))
	}
	a := res.Actions[0]
	if len(a.Params) != 1 || a.Params[0].ID != "URL" {
		t.Fatalf("ListActions 未带回 Params: %+v", a.Params)
	}
	if len(a.Presets) != 1 || a.Presets[0].Name != "首页" {
		t.Fatalf("ListActions 未带回 Presets: %+v", a.Presets)
	}
}

func TestListActionsIncludesStream(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(`id: a
title: A
command:
  run: echo hi
  stream: logcat
`), 0644)

	svc := New(registry.Load(dir, dir), nil, dir, cfgPath, filepath.Join(dir, "fragments.yaml"))
	res := svc.ListActions()
	if len(res.Actions) != 1 {
		t.Fatalf("want 1 action, got %d", len(res.Actions))
	}
	if res.Actions[0].Stream != "logcat" {
		t.Fatalf("ListActions 未带回 stream: %+v", res.Actions[0].Stream)
	}
}

func TestGetActionYamlReturnsRawWithComments(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	os.WriteFile(filepath.Join(ad, "a.yaml"), []byte("# 注释\nid: a\ntitle: A\ncommand:\n  run: echo hi\n"), 0644)
	svc := New(registry.Load(ad, dir), nil, dir, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	got, err := svc.GetActionYaml("a")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "# 注释") {
		t.Fatalf("应保留注释原文，got %q", got)
	}
}

func TestSetActionYamlValidWritesAndReloads(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	os.WriteFile(filepath.Join(ad, "a.yaml"), []byte("id: a\ntitle: A\ncommand:\n  run: echo hi\n"), 0644)
	svc := New(registry.Load(ad, dir), nil, dir, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	res, err := svc.SetActionYaml("a", "id: a\ntitle: 改名\ncommand:\n  run: echo bye\n")
	if err != nil {
		t.Fatal(err)
	}
	if res.Actions[0].Title != "改名" {
		t.Fatalf("重载后应见新标题，got %+v", res.Actions[0])
	}
	persisted, _ := svc.GetActionYaml("a")
	if !strings.Contains(persisted, "改名") {
		t.Fatalf("应落盘，got %q", persisted)
	}
}

func TestSetActionYamlRejectsBadYAML(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	orig := "id: a\ntitle: A\ncommand:\n  run: echo hi\n"
	os.WriteFile(filepath.Join(ad, "a.yaml"), []byte(orig), 0644)
	svc := New(registry.Load(ad, dir), nil, dir, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	_, err := svc.SetActionYaml("a", "id: a\n  : : :\n")
	if err == nil {
		t.Fatal("非法 yaml 应报错")
	}
	got, _ := svc.GetActionYaml("a")
	if got != orig {
		t.Fatalf("非法时不该写盘，got %q", got)
	}
}

func TestSetActionYamlRejectsValidation(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	os.WriteFile(filepath.Join(ad, "a.yaml"), []byte("id: a\ntitle: A\ncommand:\n  run: echo hi\n"), 0644)
	svc := New(registry.Load(ad, dir), nil, dir, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	// 缺 title → Validate 失败
	_, err := svc.SetActionYaml("a", "id: a\ncommand:\n  run: echo\n")
	if err == nil {
		t.Fatal("校验失败应报错")
	}
}

func TestSetActionYamlRejectsIDChange(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	os.Mkdir(ad, 0755)
	orig := "id: a\ntitle: A\ncommand:\n  run: echo hi\n"
	os.WriteFile(filepath.Join(ad, "a.yaml"), []byte(orig), 0644)
	svc := New(registry.Load(ad, dir), nil, dir, filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	_, err := svc.SetActionYaml("a", "id: b\ntitle: A\ncommand:\n  run: echo\n")
	if err == nil {
		t.Fatal("改 id 应被拒")
	}
	got, _ := svc.GetActionYaml("a")
	if got != orig {
		t.Fatalf("改 id 被拒不该写盘，got %q", got)
	}
}

// TestGetVarReferenceCountsCoversWorkflowFields 校验 workflow 中 ${VAR} 引用被正确统计：
// step.run、step.params、step.env、workflow.env、params 默认值都会经 runner.Expand
// 展开，必须计入引用计数。
// 复现场景：xdzs-debug-chain 的 find-apk step.run 引用 VOICE_DEBUG_OUTPUT 却未被计数。
func TestGetVarReferenceCountsCoversWorkflowFields(t *testing.T) {
	svc, _ := newWorkflowSvc(t, `id: chain
title: Chain
env:
  WF_ENV: "${WF_ENV_VAR}"
params:
  - id: APK_DIR
    label: 目录
    type: text
    default: "${WF_PARAM_VAR}"
steps:
  - id: find-apk
    name: 定位 APK
    run: |
      APK=$(find "${VOICE_DEBUG_OUTPUT}" -maxdepth 1 -name "*.apk" | head -1)
  - id: install
    action: adb-install
    env:
      STEP_ENV: "${STEP_ENV_VAR}"
    params:
      APK_PATH: "${APK_PATH_VAR}"
`)
	counts := svc.GetVarReferenceCounts()
	for _, name := range []string{"VOICE_DEBUG_OUTPUT", "WF_ENV_VAR", "STEP_ENV_VAR", "APK_PATH_VAR", "WF_PARAM_VAR"} {
		if counts[name] < 1 {
			t.Errorf("变量 %q 应被 workflow 引用计数 ≥1，got %d（counts=%+v）", name, counts[name], counts)
		}
	}
	// ${{ }} 表达式引用的是 step outputs，不是全局变量，不应被计入
	if _, hit := counts["steps"]; hit {
		t.Errorf("${{ }} 表达式不应被计入全局变量引用: %+v", counts)
	}
}

// TestGetVarReferenceCountsDedupesWithinField 校验同一字段内重复引用只计一次。
func TestGetVarReferenceCountsDedupesWithinField(t *testing.T) {
	svc, _ := newWorkflowSvc(t, "id: w\ntitle: W\nsteps:\n  - run: \"echo ${DUP} ${DUP}\"\n")
	if c := svc.GetVarReferenceCounts()["DUP"]; c != 1 {
		t.Fatalf("同字段内重复引用应只计一次，got %d", c)
	}
}

// TestGetVarReferenceCountsCoversActionDefaultsAndPresets 校验 action 的 params
// 默认值与 preset 值里的 ${VAR} 引用被统计（复现场景：log-spm-download 的
// OUT_DIR 默认值引用 ${LOGS_DIR} 却显示未使用）。默认值经 withActionDefaults /
// expandDirectParams 展开、preset 值提交后与其他参数一起展开，都是真实引用。
func TestGetVarReferenceCountsCoversActionDefaultsAndPresets(t *testing.T) {
	dir := t.TempDir()
	ad := filepath.Join(dir, "actions")
	if err := os.Mkdir(ad, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ad, "a.yaml"), []byte(`id: a
title: A
params:
  - id: OUT_DIR
    label: 输出目录
    type: path
    default: "${LOGS_DIR}"
presets:
  - name: 首页
    values: { OUT_DIR: "${LOGS_DIR}/sub" }
command:
  run: echo done
`), 0644); err != nil {
		t.Fatal(err)
	}
	wd := filepath.Join(dir, "workflows")
	if err := os.Mkdir(wd, 0755); err != nil {
		t.Fatal(err)
	}
	svc := New(registry.Load(ad, dir), workflow.Load(wd), dir,
		filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	// 默认值与 preset 值各一处，合计 2
	if c := svc.GetVarReferenceCounts()["LOGS_DIR"]; c != 2 {
		t.Fatalf("params 默认值与 preset 值都应计入，want 2, got %d", c)
	}
}
