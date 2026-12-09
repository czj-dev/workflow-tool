package api

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"workflow-tool/internal/registry"
	"workflow-tool/internal/workflow"
)

// 示例工作流 xdzs-phonelink-inject 的静态接线：加载真实的 actions/ 与 workflows/，逐步核对
// 步骤引用的动作、参数与输出引用。卡片改了参数名、换了 operation 的输出键，这里先报，而不是
// 等到设备上跑到一半才失败。步骤在假设备上的实际执行见 internal/adb/interact 的
// sample_workflow_test（先例：android_build_workflow_test）。

// outputRef 匹配 params 里的 steps.<id>.outputs.<key> 引用。
var outputRef = regexp.MustCompile(`\$\{\{\s*steps\.([a-z0-9-]+)\.outputs\.([A-Za-z0-9_]+)\s*\}\}`)

// emitted 是示例工作流引用了输出的 operation 写进 step outputs 的键（与 handler 的收口一致）。
var emitted = map[string][]string{
	"find-elements": {"code", "message", "matched_count", "target_id", "target_text", "target_x", "target_y", "truncated", "elements"},
}

func TestPhonelinkInjectWorkflowWiresRealCards(t *testing.T) {
	dir := t.TempDir()
	reg := registry.Load(filepath.Join("..", "..", "actions"), dir)
	svc := New(reg, workflow.Load(filepath.Join("..", "..", "workflows")), dir,
		filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	body, err := svc.GetWorkflowYaml("xdzs-phonelink-inject")
	if err != nil {
		t.Fatal(err)
	}
	def, err := workflow.ParseWorkflow([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := workflow.Validate(def); err != nil {
		t.Fatalf("示例工作流应通过校验：%v", err)
	}

	// 步骤即操作顺序：拉起测试页面 → 等应用到前台 → 点 PHONELINK → 滚到最顶端 → 点「注入
	// PHONELINK 热词」→ 定位输入框 → 点输入框 → 输入热词 → 点「注入」→ 按返回键关闭。
	// launch 是 shell 形态（PATH 上的 adb + jq），没有 operation。
	want := []struct{ id, action, operation string }{
		{"launch", "adb-debug-activity", ""},
		{"wait-app", "ui-android-wait-for-app", "wait-for-app"},
		{"open-phonelink", "ui-android-tap-text", "tap-text"},
		{"scroll-top", "ui-android-scroll-until", "scroll-until"},
		{"open-inject", "ui-android-tap-text", "tap-text"},
		{"find-input", "ui-android-find-elements", "find-elements"},
		{"tap-input", "ui-android-tap", "tap"},
		{"input-hotword", "adb-input-text", "input-text"},
		{"inject", "ui-android-tap-text", "tap-text"},
		{"close", "adb-keyevent", "press-key"},
	}
	if len(def.Steps) != len(want) {
		var ids []string
		for _, s := range def.Steps {
			ids = append(ids, s.ID+"→"+s.Action)
		}
		t.Fatalf("steps = %d 个（%s），期望 %d 个", len(def.Steps), strings.Join(ids, ", "), len(want))
	}

	byID := map[string]int{} // 步骤 id → 下标，只收已经核对过的（即执行顺序上在前的）步骤
	for i, w := range want {
		s := def.Steps[i]
		if s.ID != w.id || s.Action != w.action {
			t.Fatalf("steps[%d] = %s → %s，期望 %s → %s", i, s.ID, s.Action, w.id, w.action)
		}
		byID[s.ID] = i
		// 纯动作步骤：不带条件、重试、失败继续，也不混入 run / sleep / AI——哪一步失败就停在那一步
		if s.If != "" || s.Retry != 0 || s.ContinueOnError || s.Run != "" || s.Sleep != 0 || s.AI != "" {
			t.Errorf("steps[%d]（%s）应是纯动作步骤：if=%q retry=%d continue_on_error=%v run=%q sleep=%d ai=%q",
				i, s.ID, s.If, s.Retry, s.ContinueOnError, s.Run, s.Sleep, s.AI)
		}
		la, ok := reg.Actions[s.Action]
		if !ok {
			t.Fatalf("steps[%d] 引用的动作 %q 没有加载成功；actions/ 的加载错误：%v", i, s.Action, reg.Errors)
		}
		if got := la.Def.Command.Adb.Operation; got != w.operation {
			t.Errorf("steps[%d]（%s）应走 operation %q，实际 %q", i, s.ID, w.operation, got)
		}
		checkWiredParams(t, def, reg, i, la, byID)
	}

	// 以下逐项钉住规格里的取值；改示例时这些断言要跟着改。
	param := func(id, key string) string { return def.Steps[byID[id]].Params[key] }
	params := func(id string) map[string]string { return def.Steps[byID[id]].Params }

	// 拉起 DebugActivity 不带启动参数：停在调试入口页，而不是直接执行某个调试按钮
	if p := params("launch"); len(p) != 1 || p["ARGS"] != "[]" {
		t.Errorf("launch 应只覆盖 ARGS='[]'：%v", p)
	}
	// 等的就是拉起的那个应用：包名跟 adb-debug-activity 卡的默认值走
	launch := reg.Actions["adb-debug-activity"].Def
	pkg := param("wait-app", "PACKAGE")
	if pkg == "" || pkg != cardDefault(launch, "PACKAGE") {
		t.Errorf("wait-app 等的包 %q 应与拉起的是同一个（adb-debug-activity 卡默认 %q）", pkg, cardDefault(launch, "PACKAGE"))
	}

	// 三次按文本点击：「PHONELINK」「注入」两个字面就是整条文案，开精确匹配是防着同屏还有文案里
	// 带这两个词的别的按钮；open-inject 不开——真机上按钮文案是「注入 PHONELINK 热词
	// （APP.OPEN 改写判定）」，括号里的说明会随版本变，精确匹配等不到。
	var texts []string
	for _, id := range []string{"open-phonelink", "inject"} {
		if param(id, "EXACT") != "true" {
			t.Errorf("%s 应开精确匹配（EXACT=true）", id)
		}
		texts = append(texts, param(id, "TEXT"))
	}
	if want := []string{"PHONELINK", "注入"}; !slices.Equal(texts, want) {
		t.Errorf("开精确匹配的两步，目标依次 = %q，期望 %q", texts, want)
	}
	if p := params("open-inject"); len(p) != 1 || p["TEXT"] != "注入 PHONELINK 热词" {
		t.Errorf("open-inject 应只给 TEXT（默认包含匹配）：%v", p)
	}
	// 收尾按返回键：点「注入」后弹窗自己收起，屏上没有关闭按钮可点
	if p := params("close"); len(p) != 1 || p["KEYCODE"] != "back" {
		t.Errorf("close 应只给 KEYCODE=back：%v", p)
	}

	// 滚到最顶端是「向上滚到边」：不给 TARGET_TEXT
	if p := params("scroll-top"); len(p) != 1 || p["DIRECTION"] != "up" {
		t.Errorf("scroll-top 应只给 DIRECTION=up（滚到边）：%v", p)
	}
	// 输入框按「可输入」找，不按文本
	if p := params("find-input"); len(p) != 1 || p["EDITABLE"] != "true" {
		t.Errorf("find-input 应只给 EDITABLE=true：%v", p)
	}
	// 点的就是上一步找到的那个中心
	if x, y := param("tap-input", "X"), param("tap-input", "Y"); len(params("tap-input")) != 2 ||
		x != "${{ steps.find-input.outputs.target_x }}" || y != "${{ steps.find-input.outputs.target_y }}" {
		t.Errorf("tap-input 应点 find-input 输出的中心坐标：X=%q Y=%q", x, y)
	}
	// 先清空再输入热词；不回车——提交交给界面上的「注入」按钮
	if p := params("input-hotword"); len(p) != 2 || p["TEXT"] != "${HOTWORD}" || p["CLEAR_FIRST"] != "true" {
		t.Errorf("input-hotword 应是 TEXT=${HOTWORD}、CLEAR_FIRST=true：%v", p)
	}
	// 热词是工作流参数，带默认值：不改表单直接运行也跑得通
	if len(def.Params) != 1 || def.Params[0].ID != "HOTWORD" || def.Params[0].Type != "text" || def.Params[0].Default == "" {
		t.Errorf("工作流应声明带默认值的文本参数 HOTWORD：%+v", def.Params)
	}
}

// cardDefault 取卡片某个参数的默认值（没有声明或没有默认值为空串）。
func cardDefault(def registry.ActionDef, id string) string {
	for _, spec := range def.Params {
		if spec.ID == id {
			return spec.Default
		}
	}
	return ""
}

// checkWiredParams 核对 steps[i] 的参数写在那张卡上、必填的有值（这一步给了，或卡片有默认值），
// steps.<id>.outputs.<key> 引用的是前面已执行、且确实输出这个键的步骤。带 $ 的值留给运行时
// 展开，不看取值。
func checkWiredParams(t *testing.T, def *workflow.WorkflowDef, reg *registry.Registry, i int, la registry.LoadedAction, earlier map[string]int) {
	t.Helper()
	s := def.Steps[i]
	specs := map[string]registry.ParamSpec{}
	for _, spec := range la.Def.Params {
		specs[spec.ID] = spec
	}
	for key, value := range s.Params {
		spec, ok := specs[key]
		if !ok {
			t.Errorf("steps[%d]（%s）的参数 %s 没有在 %s 卡上声明，运行时会被忽略", i, s.ID, key, s.Action)
			continue
		}
		if strings.Contains(value, "$") {
			continue
		}
		if spec.Type == "select" && !slices.Contains(spec.Options, value) {
			t.Errorf("steps[%d]（%s）%s=%q 不在选项 %q 内", i, s.ID, key, value, spec.Options)
		}
		if spec.Type == "bool" && value != "true" && value != "false" {
			t.Errorf("steps[%d]（%s）开关参数 %s=%q，只能是 \"true\" / \"false\"", i, s.ID, key, value)
		}
	}
	for _, spec := range la.Def.Params {
		if _, given := s.Params[spec.ID]; spec.Required && !given && spec.Default == "" {
			t.Errorf("steps[%d]（%s）没给必填参数 %s，%s 卡也没有默认值", i, s.ID, spec.ID, s.Action)
		}
	}
	for key, value := range s.Params {
		for _, ref := range outputRef.FindAllStringSubmatch(value, -1) {
			id, output := ref[1], ref[2]
			j, ran := earlier[id]
			if !ran {
				t.Errorf("steps[%d]（%s）的 %s 引用了不存在或尚未执行的步骤 %q 的输出", i, s.ID, key, id)
				continue
			}
			operation := reg.Actions[def.Steps[j].Action].Def.Command.Adb.Operation
			if !slices.Contains(emitted[operation], output) {
				t.Errorf("steps[%d]（%s）的 %s 引用 steps.%s.outputs.%s，但 %s 不输出这个键", i, s.ID, key, id, output, operation)
			}
		}
	}
}
