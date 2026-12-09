package interact

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"workflow-tool/internal/actionrun"
	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
	"workflow-tool/internal/adb/binary"
	_ "workflow-tool/internal/adb/input" // 注册 input-text：示例工作流输入热词那一步要用
	"workflow-tool/internal/registry"
	"workflow-tool/internal/runner"
	"workflow-tool/internal/workflow"
)

// 样例工作流端到端：把仓库里真实的工作流文件、文档里贴的样例，经真实 executor（与 GUI、
// CLI 同一条 actionrun 构造路径）跑在假设备上。读屏按次序回放下面几块屏，断言设备依次
// 收到什么——样例是给人照着改的，它自己得先跑得通。

// ---------- 示例工作流经过的屏（视口 1920x1080）

// debugMenu 是 DebugActivity 不带启动参数时的调试入口页：一列入口，「PHONELINK」是第一项。
const debugMenu = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]">
    <node index="0" class="androidx.recyclerview.widget.RecyclerView" scrollable="true" bounds="[0,0][1920,1080]">
      <node index="0" class="android.widget.TextView" text="PHONELINK" resource-id="com.baidu.che.codriver:id/phonelink" clickable="true" bounds="[40,60][600,160]"/>
      <node index="1" class="android.widget.TextView" text="语音链路" clickable="true" bounds="[40,200][600,300]"/>
      <node index="2" class="android.widget.TextView" text="TTS 试听" clickable="true" bounds="[40,340][600,440]"/>
    </node>
  </node>
</hierarchy>`

// phonelinkTop 是 PHONELINK 页的顶端：标题下面一列功能，第一项是「注入 PHONELINK 热词」——真机上
// 按钮文案后面还带着一句说明（括号里的会随版本变），所以示例按包含匹配点它。
const phonelinkTop = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]">
    <node index="0" class="android.widget.TextView" text="PHONELINK" resource-id="com.baidu.che.codriver:id/title" bounds="[40,60][600,160]"/>
    <node index="1" class="androidx.recyclerview.widget.RecyclerView" scrollable="true" bounds="[0,200][1920,1080]">
      <node index="0" class="android.widget.Button" text="注入 PHONELINK 热词（APP.OPEN 改写判定）" resource-id="com.baidu.che.codriver:id/inject_hotword" clickable="true" bounds="[40,240][800,360]"/>
      <node index="1" class="android.widget.Button" text="清除热词" clickable="true" bounds="[40,420][800,540]"/>
      <node index="2" class="android.widget.Button" text="连接状态" clickable="true" bounds="[40,600][800,720]"/>
    </node>
  </node>
</hierarchy>`

// phonelinkScrolled 是同一页停在半路的样子：第一行已经滚出屏幕。
const phonelinkScrolled = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]">
    <node index="0" class="android.widget.TextView" text="PHONELINK" resource-id="com.baidu.che.codriver:id/title" bounds="[40,60][600,160]"/>
    <node index="1" class="androidx.recyclerview.widget.RecyclerView" scrollable="true" bounds="[0,200][1920,1080]">
      <node index="0" class="android.widget.Button" text="清除热词" clickable="true" bounds="[40,240][800,360]"/>
      <node index="1" class="android.widget.Button" text="连接状态" clickable="true" bounds="[40,420][800,540]"/>
      <node index="2" class="android.widget.Button" text="日志" clickable="true" bounds="[40,600][800,720]"/>
    </node>
  </node>
</hierarchy>`

// injectDialog 是点开「注入 PHONELINK 热词」后的弹窗：输入框里留着上次的热词，右下是「取消」
// 与「注入」。弹窗没有关闭按钮——点「注入」后它自己收起（真机验收时确认），所以示例的最后
// 一步是按返回键离开，而不是找按钮点。
const injectDialog = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]">
    <node index="0" class="android.widget.LinearLayout" bounds="[460,290][1460,790]">
      <node index="0" class="android.widget.TextView" text="[Mock]PhoneLink 热词" resource-id="com.baidu.che.codriver:id/title" bounds="[460,290][1460,390]"/>
      <node index="1" class="android.widget.EditText" resource-id="com.baidu.che.codriver:id/hotword" text="上次的热词" focusable="true" bounds="[500,430][1420,550]"/>
      <node index="2" class="android.widget.Button" text="取消" clickable="true" bounds="[900,630][1140,750]"/>
      <node index="3" class="android.widget.Button" text="注入" resource-id="com.baidu.che.codriver:id/inject" clickable="true" bounds="[1180,630][1420,750]"/>
    </node>
  </node>
</hierarchy>`

// ---------- 夹具

// sampleStep 是示例工作流各步骤的执行次序（去掉 launch 之后，从 0 起），取某一步的结果时按名字读。
var sampleStep = map[string]int{
	"wait-app":       0,
	"open-phonelink": 1,
	"scroll-top":     2,
	"open-inject":    3,
	"find-input":     4,
	"tap-input":      5,
	"input-hotword":  6,
	"inject":         7,
	"close":          8,
}

// sampleScreens 是示例工作流一路读到的七帧，按读屏次序：调试入口页一帧；PHONELINK 页四帧——
// 先停在半路，滑一次回到顶端，再滑一次画面没变即到边，点「注入 PHONELINK 热词」时又读到一次
// 顶端；之后查找输入框、点「注入」各读一帧弹窗。最后按返回键，不读屏。
var sampleScreens = []string{
	debugMenu, phonelinkScrolled, phonelinkTop, phonelinkTop, phonelinkTop, injectDialog, injectDialog,
}

// recordingInput 是只记日志的 input 分支（与 fakeDevice 的同款）。
const recordingInput = `  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG" ;;`

// rejectingInput 让点「注入」（中心 1300,690）被系统拒绝：手势注入失败，其余设备端命令照常。
const rejectingInput = `  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; case "$2 $3 $4" in "tap 1300 690")` +
	` echo "Error: Injecting to another application requires INJECT_EVENTS" >&2; exit 1 ;; esac ;;`

// sampleDevice 造示例工作流用的假设备：应用已在前台，装了 ADBKeyboard 而当前输入法是别的
// （输入完要切回去）。input 是 input 子命令的分支；tail 接其余分支（读屏回放、截屏）。
func sampleDevice(t *testing.T, input string, tail ...string) string {
	t.Helper()
	deviceEnv(t)
	return adbtest.Script(append([]string{
		input,
		"  dumpsys) cat <<'DUMP'\n" + activityDump("com.baidu.che.codriver/.DebugActivity") + "DUMP\n  ;;",
		`  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "package:com.android.adbkeyboard" ;;`,
		`  settings) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "com.other.inputmethod/.SoftKeyboard" ;;`,
		`  ime) shift 3; echo "$*" >> "$FAKE_ADB_LOG" ;;`,
		`  am) shift 3; echo "$*" >> "$FAKE_ADB_LOG" ;;`,
	}, tail...)...)
}

// tappedOpen 是打开弹窗那几步发给设备的手势：点 PHONELINK 入口，滑两次回到顶端，点「注入
// PHONELINK 热词」，再点上一步找到的输入框中心。
var tappedOpen = []string{
	"input tap 320 110",
	"input swipe 960 270 960 810 300",
	"input swipe 960 270 960 810 300",
	"input tap 420 300",
	"input tap 960 490",
}

// typedHotword 是输入热词那一步发给设备的命令：经 ADBKeyboard 先清空焦点文本框，再广播热词，
// 最后把输入法切回原来的。
func typedHotword(hotword string) []string {
	return []string{
		"pm list packages com.android.adbkeyboard",
		"settings get secure default_input_method",
		"ime enable com.android.adbkeyboard/.AdbIME",
		"ime set com.android.adbkeyboard/.AdbIME",
		"am broadcast -a ADB_CLEAR_TEXT",
		"am broadcast -a ADB_INPUT_B64 --es msg " + base64.StdEncoding.EncodeToString([]byte(hotword)),
		"ime set com.other.inputmethod/.SoftKeyboard",
	}
}

// sampleRun 是一次样例工作流运行带回的东西。
type sampleRun struct {
	res     runner.Result   // 工作流整体结果
	results []runner.Result // 动作步骤的结果，按执行次序（失败即停的后面没有结果，跳过的也没有）
	done    []string        // step-done 事件：下标:退出码
	skipped []string        // step-skip 事件：下标
	errors  []string        // 各步骤推到 stderr 的行，失败时用来看原因
	vars    map[string]any  // 这次运行用的参数：工作流声明的默认值叠上表单值
}

// runDef 在假设备上跑一份工作流定义：params 是表单值，叠在工作流声明的默认值之上（不改表单
// 直接运行的语义）；内联 run 步骤走真实 shell。
func runDef(t *testing.T, def *workflow.WorkflowDef, script string, params map[string]any) sampleRun {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	reg := registry.Load(filepath.Join(root, "actions"), root)

	// GUI 与 CLI 起跑前都先给工作流参数补上声明的默认值
	vars := map[string]any{"ADB_SERIAL": "fake"}
	for _, spec := range def.Params {
		if spec.Default != "" {
			vars[spec.ID] = spec.Default
		}
	}
	for key, value := range params {
		vars[key] = value
	}

	adbPath := adbtest.ADBPath(t, script)
	run, shellRun := actionrun.WorkflowCallbacks(reg, actionrun.Deps{
		ADBPaths: func() binary.Paths { return binary.Paths{Adb: adbPath} },
	}, vars)
	out := sampleRun{vars: vars}
	out.res = (&workflow.Executor{}).Execute(context.Background(), workflow.LoadedWorkflow{Def: *def},
		func(req workflow.ActionRequest) runner.Result {
			res := run(req)
			out.results = append(out.results, res)
			return res
		},
		shellRun, nil, vars,
		func(stream, line string) {
			switch stream {
			case "step-done":
				out.done = append(out.done, line)
			case "step-skip":
				out.skipped = append(out.skipped, line)
			case "stderr":
				out.errors = append(out.errors, line)
			}
		})
	return out
}

// runSample 跑一遍仓库里的示例工作流 workflows/xdzs-phonelink-inject.yaml。第 1 步 launch 是
// shell 形态（PATH 上的 adb 与 jq），这里不跑——它的参数由 api 包的静态接线用例核对。
func runSample(t *testing.T, script string, params map[string]any) sampleRun {
	t.Helper()
	def := sampleWorkflow(t)
	def.Steps = def.Steps[1:]
	return runDef(t, def, script, params)
}

// sampleWorkflow 经真实的加载器取出示例工作流的定义（文件有问题在这里就报）。
func sampleWorkflow(t *testing.T) *workflow.WorkflowDef {
	t.Helper()
	wfs := workflow.Load(filepath.Join("..", "..", "..", "workflows"))
	wf, ok := wfs.Workflows["xdzs-phonelink-inject"]
	if !ok {
		var problems []string
		for _, e := range wfs.Errors {
			problems = append(problems, e.File+": "+e.Error)
		}
		t.Fatalf("示例工作流没有加载成功；workflows/ 的加载错误：%v", problems)
	}
	return &wf.Def
}

// ---------- 示例工作流 xdzs-phonelink-inject

// 九个 adb 形态步骤按序跑通，设备依次收到：点 PHONELINK → 滑两次回到顶端 → 点「注入 PHONELINK
// 热词（APP.OPEN 改写判定）」→ 点输入框 → 清空并输入热词 → 点「注入」→ 按返回键离开。
func TestSampleWorkflowInjectsHotwordEndToEnd(t *testing.T) {
	run := runSample(t, sampleDevice(t, recordingInput, screenSteps(sampleScreens...)...), nil)
	if run.res.ExitCode != 0 {
		t.Fatalf("示例工作流退出码 %d（err=%v）；stderr：%q", run.res.ExitCode, run.res.Err, run.errors)
	}

	// 九步全部成功
	if len(run.done) != len(sampleStep) || len(run.results) != len(sampleStep) {
		t.Fatalf("应跑完 %d 步：step-done %q，有结果的步骤 %d 个", len(sampleStep), run.done, len(run.results))
	}
	for i, res := range run.results {
		if want := strconv.Itoa(i) + ":0"; run.done[i] != want || res.ExitCode != 0 {
			t.Errorf("steps[%d] 退出码 %d，step-done %q，期望 %q", i, res.ExitCode, run.done[i], want)
		}
	}

	outputs := func(id string) map[string]string { return run.results[sampleStep[id]].Outputs }

	// PHONELINK 页停在半路：滑一次回到顶端，再滑一次画面没变即到边
	if got := outputs("scroll-top")["swipes"]; got != "2" {
		t.Errorf("滚到最顶端应滑 2 次，outputs.swipes = %q", got)
	}
	// 步骤之间靠 outputs 接力：查找输入框那一步交回的中心，就是下一步点下去的坐标
	find, tap := outputs("find-input"), outputs("tap-input")
	if find["target_id"] != "el_02" || find["target_x"] != "960" || find["target_y"] != "490" {
		t.Errorf("find-input 应交回输入框的中心：outputs = %v", find)
	}
	if tap["target_x"] != find["target_x"] || tap["target_y"] != find["target_y"] {
		t.Errorf("tap-input 应点 find-input 找到的中心：tap = %v，find = %v", tap, find)
	}
	// 读屏 / 触手那几步都带回结果码：写条件分支、排错都读它
	for _, id := range []string{"wait-app", "open-phonelink", "scroll-top", "open-inject", "find-input", "tap-input", "inject", "close"} {
		if outputs(id)["code"] != adb.CodeOK || outputs(id)["success"] != "true" {
			t.Errorf("%s 的 outputs = %v，期望 code=OK、success=true", id, outputs(id))
		}
	}

	want := append(append([]string{}, tappedOpen...), typedHotword(fmt.Sprint(run.vars["HOTWORD"]))...)
	wantGestures(t, append(want, "input tap 1300 690", "input keyevent 4")...)
}

// 哪一步失败就停在那一步：点「注入」被系统拒绝（ADB_ERROR），后面的返回键不再按；失败的那一步
// 带回结果码与现场截图，写条件分支、排错都用得上。
func TestSampleWorkflowStopsAtFailedStepAndKeepsScreenshot(t *testing.T) {
	dir := t.TempDir()
	// 读到点「注入」那一帧（第 7 帧）为止：工作流停在这一步，之后的屏不会被读到
	script := sampleDevice(t, rejectingInput, append(screenSteps(sampleScreens[:7]...), pngBranch(t))...)
	run := runSample(t, script, map[string]any{"OUTPUT_DIR": dir})

	if run.res.ExitCode != adb.ExitCodeFor(adb.CodeADBError) {
		t.Fatalf("示例工作流退出码 %d，期望 %d；stderr：%q",
			run.res.ExitCode, adb.ExitCodeFor(adb.CodeADBError), run.errors)
	}
	// 停在「注入」那一步：它之前的都成功，它之后的没有结果
	last := sampleStep["inject"]
	if len(run.done) != last+1 || len(run.results) != last+1 || run.done[last] != strconv.Itoa(last)+":1" {
		t.Fatalf("应停在「注入」那一步：step-done %q，有结果的步骤 %d 个", run.done, len(run.results))
	}
	failed := run.results[last].Outputs
	if failed["code"] != adb.CodeADBError || failed["success"] != "false" || !strings.Contains(failed["message"], "Injecting") {
		t.Errorf("inject 的 outputs = %v，期望 code=ADB_ERROR、原因带 adb 的报错", failed)
	}
	shot := failed["screenshot_path"]
	if filepath.Dir(shot) != dir {
		t.Fatalf("screenshot_path = %q，应落在 OUTPUT_DIR %q 下", shot, dir)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 1 {
		t.Errorf("现场截图应落盘且只留一张：err=%v，目录里是 %v", err, left)
	}

	// 设备收到：打开弹窗那几步的手势、输入热词的命令，然后是被拒绝的那一下点击，最后只截一张现场图
	want := append(append(append([]string{}, tappedOpen...), typedHotword(fmt.Sprint(run.vars["HOTWORD"]))...), "input tap 1300 690", "shot")
	wantGestures(t, want...)
}

// ---------- 文档里的样例

// docWorkflow 取出 docs/workflow.md 里 id 为 id 的那段 yaml 样例，回传解析后的定义与原文。
// 样例是给人照着改的：用例读的就是文档里那一段，所以解析比加载器更严（字段名写错即报错，
// 而不是被当成未知字段静默忽略），再过一遍加载时的校验——照抄进 workflows/ 得能用。
func docWorkflow(t *testing.T, id string) (*workflow.WorkflowDef, string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "workflow.md"))
	if err != nil {
		t.Fatal(err)
	}
	const open = "```yaml\n"
	text, from := string(data), 0
	for {
		i := strings.Index(text[from:], open)
		if i < 0 {
			t.Fatalf("docs/workflow.md 里没有 id 为 %s 的 yaml 样例", id)
		}
		start := from + i + len(open)
		end := strings.Index(text[start:], "\n```")
		if end < 0 {
			t.Fatalf("docs/workflow.md 里 id 为 %s 的样例所在代码块没有收尾", id)
		}
		body := text[start : start+end+1]
		if !strings.HasPrefix(body, "id: "+id+"\n") {
			from = start + end
			continue
		}
		dec := yaml.NewDecoder(strings.NewReader(body))
		dec.KnownFields(true)
		var def workflow.WorkflowDef
		if err := dec.Decode(&def); err != nil {
			t.Fatalf("docs/workflow.md 的 %s 样例解析失败：%v", id, err)
		}
		if err := workflow.Validate(&def); err != nil {
			t.Fatalf("docs/workflow.md 的 %s 样例过不了加载校验：%v", id, err)
		}
		return &def, body
	}
}

// 文档里贴的示例工作流就是仓库里的那一份：改了文件要同步改文档，两处不能各说各的。
func TestDocPhonelinkSampleMatchesWorkflowFile(t *testing.T) {
	_, doc := docWorkflow(t, "xdzs-phonelink-inject")
	file, err := os.ReadFile(filepath.Join("..", "..", "..", "workflows", "xdzs-phonelink-inject.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(doc) != strings.TrimSpace(string(file)) {
		t.Errorf("docs/workflow.md 里的示例与 workflows/xdzs-phonelink-inject.yaml 不一致\n--- 文档\n%s\n--- 文件\n%s", doc, file)
	}
}

// 文档里的滚动查找样例：目标翻两屏才出现，读到即停，点在它的可见中心；没找到那一支跳过。
func TestDocScrollFindSampleTapsTargetItScrolledTo(t *testing.T) {
	def, _ := docWorkflow(t, "scroll-find-tap")
	run := runDef(t, def, fakeDevice(t, screenSteps(pageOne, pageTwo, pageThree)...), map[string]any{"TARGET": "目标"})
	if run.res.ExitCode != 0 {
		t.Fatalf("样例退出码 %d（err=%v）；stderr：%q", run.res.ExitCode, run.res.Err, run.errors)
	}
	if done, skip := strings.Join(run.done, " "), strings.Join(run.skipped, " "); done != "0:0 1:0" || skip != "2" {
		t.Fatalf("step-done %q、step-skip %q，期望滚动查找与点击成功、没找到那一支跳过", run.done, run.skipped)
	}
	// 点的就是滚动查找交回的那个中心
	if find, tap := run.results[0].Outputs, run.results[1].Outputs; find["target_x"] == "" || tap["target_x"] != find["target_x"] || tap["target_y"] != find["target_y"] {
		t.Errorf("点击应落在 find 交回的中心：find = %v，tap = %v", find, tap)
	}
	// 读 → 滑 → 读 → 滑 → 读到目标即停，再点它的中心
	wantGestures(t, halfDown, halfDown, "input tap 320 190")
}

// 同一段样例，目标一直不出现：滚动查找滑满次数报 TIMEOUT 并截屏留证；「点击」跳过，「没找到」
// 把工作流判为失败——结果码写进了 outputs，后面的步骤按它分支。
func TestDocScrollFindSampleFailsWhenTargetNeverAppears(t *testing.T) {
	def, _ := docWorkflow(t, "scroll-find-tap")
	dir := t.TempDir()
	pages := screenSteps(pageOne, pageTwo, listPage("条目 7", "条目 8"), listPage("条目 9", "条目 10"))
	run := runDef(t, def, fakeDevice(t, append(pages, pngBranch(t))...), map[string]any{"TARGET": "没有的", "OUTPUT_DIR": dir})

	if run.res.ExitCode != 1 {
		t.Fatalf("样例退出码 %d，期望「没找到」那一步的 1；stderr：%q", run.res.ExitCode, run.errors)
	}
	// 「没找到」那一支把条目名带进原因：工作流参数在内联 run 步骤里也取得到
	if echo := strings.Join(run.errors, "\n"); !strings.Contains(echo, "没找到 没有的") {
		t.Errorf("「没找到」那一步应把条目名写进 stderr，实际：%q", run.errors)
	}
	if done, skip := strings.Join(run.done, " "), strings.Join(run.skipped, " "); done != "0:1 2:1" || skip != "1" {
		t.Fatalf("step-done %q、step-skip %q，期望滚动查找失败、点击跳过、没找到判失败", run.done, run.skipped)
	}
	find := run.results[0].Outputs
	if find["code"] != adb.CodeTimeout || filepath.Dir(find["screenshot_path"]) != dir {
		t.Errorf("find 的 outputs = %v，期望 code=TIMEOUT、现场截图落在 OUTPUT_DIR 下", find)
	}
	// 滑满 MAX_SWIPES 就收手，一下都没点，只截一张现场图
	wantGestures(t, halfDown, halfDown, halfDown, halfDown, halfDown, "shot")
}
