package screen

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

// 读屏 handler 的端到端用例一律经真实 ADBRunner + 登记表调用，adb 换成假脚本（夹具见
// internal/adb/adbtest）。

// runADB 经真实 runner 执行一次 operation，script 即假 adb 的行为。
func runADB(t *testing.T, operation, script string, params map[string]any) adbtest.Output {
	t.Helper()
	return adbtest.Run(t, operation, script, params)
}

// readScreen 以给定参数跑一次 read-screen，假 adb 回放 adbtest.DumpFixture。
func readScreen(t *testing.T, params map[string]any) adbtest.Output {
	t.Helper()
	return runADB(t, "read-screen", adbtest.DumpScript(adbtest.DumpFixture, ""), params)
}

// findElements 以给定参数跑一次 find-elements，假 adb 回放 adbtest.DumpFixture。
func findElements(t *testing.T, params map[string]any) adbtest.Output {
	t.Helper()
	return runADB(t, "find-elements", adbtest.DumpScript(adbtest.DumpFixture, ""), params)
}

func outputElements(t *testing.T, o adbtest.Output) []ScreenElement {
	t.Helper()
	var els []ScreenElement
	if err := json.Unmarshal([]byte(o.Result.Outputs["elements"]), &els); err != nil {
		t.Fatalf("outputs.elements is not a JSON array: %v (%q)", err, o.Result.Outputs["elements"])
	}
	return els
}

func elementTexts(els []ScreenElement) string {
	texts := make([]string, len(els))
	for i, el := range els {
		texts[i] = el.Text
	}
	return strings.Join(texts, ",")
}

func TestReadScreenOutputsSummary(t *testing.T) {
	out := readScreen(t, nil)
	res := out.Result
	if res.ExitCode != 0 || res.Err != nil || len(out.Stderr) != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	if els := outputElements(t, out); len(els) != 9 || elementTexts(els) != "PHONELINK,设置,,,系统设置,返回,半露出,左侧半露,记住我" {
		t.Fatalf("elements = %v", lines(els))
	}
	want := map[string]string{
		"exit_code": "0", "success": "true",
		"code": "OK", "width": "1920", "height": "1080", "element_count": "9",
		"package_name": "com.baidu.che.codriver", "truncated": "false",
	}
	for key, value := range want {
		if res.Outputs[key] != value {
			t.Errorf("outputs.%s = %q, want %q", key, res.Outputs[key], value)
		}
	}
	if want := "读到 9 个元素（1920x1080，com.baidu.che.codriver）"; res.Outputs["message"] != want {
		t.Errorf("message = %q, want %q", res.Outputs["message"], want)
	}
}

// 元素摘要走树块渲染（卡片声明 hmi.tree 后前端原地渲染、可搜索）。
func TestReadScreenEmitsFlatTree(t *testing.T) {
	out := readScreen(t, nil)
	if out.Trees != 1 || !out.Frame.DefaultExpandAll {
		t.Fatalf("trees=%d frame=%+v", out.Trees, out.Frame)
	}
	// 根节点汇总屏幕信息，元素是它的扁平子节点
	root := out.Frame.Nodes[0]
	if out.Frame.Title != "屏幕元素" || root.Label != "com.baidu.che.codriver" || root.Kind != "screen" ||
		root.Detail != "1920x1080 · 9 个元素" {
		t.Errorf("title=%q root=%+v", out.Frame.Title, root)
	}
	if len(root.Children) != 9 {
		t.Fatalf("root children = %d", len(root.Children))
	}
	// 节点：Label 是加引号的文本，Kind 是 class 短名，Detail 是「编号 · 标记 · 可见中心 · 包围盒」
	btn := root.Children[1]
	if btn.Label != `"设置"` || btn.Kind != "Button" || btn.Detail != "el_02 · clickable · 中心 1740,110 · [1600,60][1880,160]" {
		t.Errorf("button node = %+v", btn)
	}
	// 点叶子复制的是可见中心坐标，可直接粘进点击类动作的 X / Y
	if btn.Path != "1740,110" {
		t.Errorf("button path = %q", btn.Path)
	}
	// 无文本的元素：Label 退到 resource-id
	if edit := root.Children[2]; edit.Label != "com.baidu.che.codriver:id/edit" || edit.Detail != "el_03 · editable · 中心 620,250 · [40,200][1200,300]" {
		t.Errorf("edit node = %+v", edit)
	}
	if plain := root.Children[0]; plain.Label != `"PHONELINK"` || plain.Kind != "TextView" || plain.Detail != "el_01 · 中心 320,110 · [40,60][600,160]" {
		t.Errorf("plain text node = %+v", plain)
	}
}

func TestReadScreenFilters(t *testing.T) {
	interactive := readScreen(t, map[string]any{"INTERACTIVE_ONLY": true})
	if els := outputElements(t, interactive); len(els) != 5 || elementTexts(els) != "设置,,,返回,记住我" {
		t.Fatalf("INTERACTIVE_ONLY elements = %v", lines(els))
	}
	viewport := readScreen(t, map[string]any{"VIEWPORT_ONLY": "true"})
	if els := outputElements(t, viewport); len(els) != 7 || elementTexts(els) != "PHONELINK,设置,,,系统设置,返回,记住我" {
		t.Fatalf("VIEWPORT_ONLY elements = %v", lines(els))
	}
}

// 根节点包围盒不可用时回退 wm size，并按它裁剪。
func TestReadScreenViewportFallsBackToWMSize(t *testing.T) {
	xmlData := strings.Replace(adbtest.DumpFixture, `bounds="[0,0][1920,1080]"`, `bounds="[0,0][0,0]"`, 1)
	// Override size 优先于 Physical size
	out := runADB(t, "read-screen", adbtest.DumpScript(xmlData, "Physical size: 1280x720\nOverride size: 1000x600\n"), nil)
	if out.Result.ExitCode != 0 || out.Result.Outputs["width"] != "1000" || out.Result.Outputs["height"] != "600" {
		t.Fatalf("got %s width=%q height=%q", out.Brief(), out.Result.Outputs["width"], out.Result.Outputs["height"])
	}
	els := outputElements(t, out)
	// 视口变成 1000x600：右侧的「设置」按钮整块落在视口外，输入框与列表被裁到视口边缘
	if elementTexts(els) != "PHONELINK,,,系统设置" {
		t.Fatalf("elements = %v", lines(els))
	}
	if edit := els[1]; edit.ClassName != "EditText" || edit.Bounds != (Bounds{X: 40, Y: 200, W: 960, H: 100, CX: 520, CY: 250}) {
		t.Errorf("edit bounds should be clipped to the wm-size viewport: %+v", edit.Bounds)
	}
}

// 空 dump 没有根节点：视口回退 wm size，仍是成功（0 个元素，输出里注明，不发树块）。
func TestReadScreenEmptyDump(t *testing.T) {
	out := runADB(t, "read-screen", adbtest.DumpScript(`<hierarchy rotation="0"/>`, "Physical size: 1920x1080"), nil)
	res := out.Result
	if res.ExitCode != 0 || res.Outputs["code"] != "OK" || res.Outputs["elements"] != "[]" || res.Outputs["element_count"] != "0" ||
		res.Outputs["width"] != "1920" || res.Outputs["height"] != "1080" {
		t.Fatalf("got %s elements=%q element_count=%q width=%q height=%q", out.Brief(),
			res.Outputs["elements"], res.Outputs["element_count"], res.Outputs["width"], res.Outputs["height"])
	}
	if want := "屏幕上没有可感知的元素（空 dump，1920x1080）"; res.Outputs["message"] != want {
		t.Errorf("message = %q, want %q", res.Outputs["message"], want)
	}
	if out.Trees != 0 || len(out.Stdout) != 1 || out.Stdout[0] != res.Outputs["message"] {
		t.Fatalf("empty dump should print one line instead of a tree: trees=%d stdout=%v", out.Trees, out.Stdout)
	}
}

func TestReadScreenTruncatesOutputAtCap(t *testing.T) {
	var xml strings.Builder
	xml.WriteString(`<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" package="com.big" bounds="[0,0][1920,1080]">`)
	for i := 0; i < 600; i++ {
		xml.WriteString(`<node index="` + strconv.Itoa(i) + `" class="android.widget.TextView" text="行 ` + strconv.Itoa(i) + `" bounds="[0,` + strconv.Itoa(i%1000) + `][400,` + strconv.Itoa(i%1000+40) + `]"/>`)
	}
	xml.WriteString(`</node></hierarchy>`)
	out := runADB(t, "read-screen", adbtest.DumpScript(xml.String(), ""), nil)
	res := out.Result
	if res.ExitCode != 0 || res.Outputs["truncated"] != "true" || res.Outputs["element_count"] != "600" {
		t.Fatalf("got %s truncated=%q element_count=%q", out.Brief(), res.Outputs["truncated"], res.Outputs["element_count"])
	}
	// 只截输出：elements 止于第 500 个，总数照实报告
	if els := outputElements(t, out); len(els) != MaxOutputElements || els[MaxOutputElements-1].ID != "el_500" {
		t.Fatalf("outputs.elements has %d elements, last id %s", len(els), els[len(els)-1].ID)
	}
	if !strings.Contains(res.Outputs["message"], "仅输出前 500 个") {
		t.Errorf("message = %q", res.Outputs["message"])
	}
	// 树块 = 500 个元素 + 1 个截断标记节点，注明还有多少个没输出
	if out.Trees != 1 || len(out.Frame.Nodes) != 1 {
		t.Fatalf("trees=%d", out.Trees)
	}
	children := out.Frame.Nodes[0].Children
	marker := children[len(children)-1]
	if len(children) != MaxOutputElements+1 || !strings.Contains(marker.Detail, "截断") || !strings.Contains(marker.Detail, "100") {
		t.Fatalf("tree children = %d, marker = %+v", len(children), marker)
	}
}

func TestReadScreenDumpFailureIsADBError(t *testing.T) {
	// dump 失败信息可能走 stdout 且 exit code 为 0
	out := runADB(t, "read-screen", adbtest.Script(`  uiautomator) echo "ERROR: could not get idle state." ;;`), nil)
	// 失败时 stderr 只有一行可读原因
	if out.Result.ExitCode != 1 || out.Result.Outputs["code"] != adb.CodeADBError ||
		len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "idle") {
		t.Fatalf("got %s", out.Brief())
	}
}

func TestReadScreenDeviceOffline(t *testing.T) {
	out := runADB(t, "read-screen", `echo "error: device offline" >&2; exit 1`, nil)
	if out.Result.ExitCode != 1 || out.Result.Outputs["code"] != adb.CodeDeviceOffline {
		t.Fatalf("got %s", out.Brief())
	}
}

func TestFindElementsOutputs(t *testing.T) {
	out := findElements(t, map[string]any{"TEXT": "设置"})
	res := out.Result
	if res.ExitCode != 0 || res.Outputs["code"] != "OK" || res.Outputs["matched_count"] != "2" {
		t.Fatalf("got %s", out.Brief())
	}
	// target_* 是首个命中的可见中心：后续步骤可直接按坐标点
	if res.Outputs["target_x"] != "1740" || res.Outputs["target_y"] != "110" ||
		res.Outputs["target_text"] != "设置" || res.Outputs["target_id"] != "el_02" {
		t.Errorf("target outputs = x %s y %s text %q id %q", res.Outputs["target_x"], res.Outputs["target_y"], res.Outputs["target_text"], res.Outputs["target_id"])
	}
	if els := outputElements(t, out); elementTexts(els) != "设置,系统设置" {
		t.Errorf("elements = %v", lines(els))
	}
	// 树块列出全部命中，根节点点明目标
	if out.Trees != 1 || len(out.Frame.Nodes[0].Children) != 2 || out.Frame.Title != "匹配元素 · 2 个" ||
		out.Frame.Nodes[0].Label != `文本包含「设置」` || out.Frame.Nodes[0].Detail != "目标 el_02 · 中心 1740,110" {
		t.Errorf("trees=%d frame=%+v", out.Trees, out.Frame)
	}

	exact := findElements(t, map[string]any{"TEXT": "设置", "EXACT": true}).Result
	if exact.Outputs["matched_count"] != "1" || exact.Outputs["target_x"] != "1740" {
		t.Errorf("EXACT: got %s", adbtest.Output{Result: exact}.Brief())
	}

	// 只按标记过滤（示例工作流用它定位输入框），不要求文本
	editable := findElements(t, map[string]any{"EDITABLE": "true"}).Result
	if editable.Outputs["matched_count"] != "1" || editable.Outputs["target_x"] != "620" || editable.Outputs["target_y"] != "250" {
		t.Errorf("EDITABLE: got %s", adbtest.Output{Result: editable}.Brief())
	}

	// 多个命中时用 INDEX 指定第几个（从 1 起）作为目标；elements 仍是全部命中
	second := findElements(t, map[string]any{"TEXT": "设置", "INDEX": 2})
	if second.Result.Outputs["matched_count"] != "2" || second.Result.Outputs["target_text"] != "系统设置" ||
		second.Result.Outputs["target_x"] != "320" || second.Result.Outputs["target_y"] != "390" {
		t.Errorf("INDEX=2: got %s", second.Brief())
	}
	if els := outputElements(t, second); elementTexts(els) != "设置,系统设置" {
		t.Errorf("elements = %v", lines(els))
	}
}

func TestFindElementsNotFound(t *testing.T) {
	out := findElements(t, map[string]any{"TEXT": "不存在的文本"})
	res := out.Result
	// 原因里带上屏幕上有多少元素：0 个说明读屏本身就没读到东西
	if res.ExitCode != 1 || res.Outputs["code"] != adb.CodeTargetNotFound || res.Outputs["matched_count"] != "0" ||
		res.Outputs["elements"] != "[]" {
		t.Fatalf("got %s matched_count=%q elements=%q", out.Brief(), res.Outputs["matched_count"], res.Outputs["elements"])
	}
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "不存在的文本") || !strings.Contains(out.Stderr[0], "9 个元素") {
		t.Fatalf("stderr = %v", out.Stderr)
	}
	if out.Trees != 0 {
		t.Fatalf("no tree expected on miss, got %d", out.Trees)
	}
}

// INDEX 越界是参数错误（退出码 2），不是没找到；非法的布尔过滤器同理。
func TestFindElementsRejectsBadParams(t *testing.T) {
	for _, params := range []map[string]any{
		{"TEXT": "设置", "INDEX": 3}, {"TEXT": "设置", "INDEX": 0}, {"TEXT": "设置", "INDEX": "second"},
		{"CLICKABLE": "maybe"}, {"EDITABLE": "yes please"},
	} {
		res := findElements(t, params).Result
		if res.ExitCode != 2 || res.Outputs["code"] != adb.CodeInvalidParam {
			t.Errorf("%v: got %s", params, adbtest.Output{Result: res}.Brief())
		}
	}
}
