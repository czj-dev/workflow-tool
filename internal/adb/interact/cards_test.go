package interact

import (
	"os"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
	"workflow-tool/internal/registry"
)

// 触手卡接线：加载仓库里真实的 actions/ 目录，把卡片经 actionrun.Build（GUI 直跑与
// workflow action step 共用的构造入口）跑在假设备上——卡片里的 operation、参数名与预设值
// 要真能驱动 handler（先例：screen 包的 cards_test）。

// injectScreen 是「注入 PHONELINK 热词」页面的样子：示例工作流要点的几样东西都在，
// 「PHONELINK」既是标题又出现在「注入 PHONELINK 热词」里（包含匹配会命中两个）。
const injectScreen = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" resource-id="com.baidu.che.codriver:id/root" bounds="[0,0][1920,1080]">
    <node index="0" class="android.widget.LinearLayout" bounds="[0,0][1920,1080]">
      <node index="0" class="android.widget.TextView" text="PHONELINK" resource-id="com.baidu.che.codriver:id/title" bounds="[40,60][400,160]"/>
      <node index="1" class="android.widget.Button" text="注入 PHONELINK 热词" resource-id="com.baidu.che.codriver:id/inject_hotword" clickable="true" bounds="[1560,60][1880,160]"/>
      <node index="2" class="android.widget.EditText" resource-id="com.baidu.che.codriver:id/hotword" focusable="true" bounds="[40,200][1520,300]"/>
      <node index="3" class="android.widget.Button" text="注入" resource-id="com.baidu.che.codriver:id/inject" clickable="true" bounds="[1560,200][1880,300]"/>
      <node index="4" class="android.widget.ImageButton" content-desc="X" resource-id="com.baidu.che.codriver:id/close" clickable="true" bounds="[1840,0][1920,80]"/>
    </node>
  </node>
</hierarchy>`

// checkPresets 逐个「双击预设直接运行」：卡片走的就是 operation；每个预设都成功，且设备恰好
// 收到 want[预设名] 那几条命令（换行分隔）。双击预设只带预设值起跑，所以必填参数必须在
// 预设里给全。want 里没被卡片覆盖到的预设名报缺少，卡片里多出的预设报「未断言」。
func checkPresets(t *testing.T, la registry.LoadedAction, operation, script string, want map[string]string) {
	t.Helper()
	if la.Def.Command.Adb.Operation != operation {
		t.Errorf("%s 卡应走 %s：实际 operation=%q", la.Def.ID, operation, la.Def.Command.Adb.Operation)
	}
	required := map[string]bool{}
	for _, spec := range la.Def.Params {
		if spec.Required {
			required[spec.ID] = true
		}
	}
	left := map[string]bool{}
	for name := range want {
		left[name] = true
	}
	for _, p := range la.Def.Presets {
		delete(left, p.Name)
		device, ok := want[p.Name]
		if !ok {
			t.Errorf("%s 卡的预设「%s」没有对应的断言", la.Def.ID, p.Name)
			continue
		}
		for id := range required {
			if _, given := p.Values[id]; !given {
				t.Errorf("%s 卡预设「%s」没给必填参数 %s：双击直接运行会报 INVALID_PARAM", la.Def.ID, p.Name, id)
			}
		}
		resetDevice()
		out := adbtest.RunCard(t, la, script, adbtest.PresetParams(p.Values))
		if out.Result.ExitCode != 0 || out.Result.Outputs["code"] != adb.CodeOK {
			t.Errorf("%s 卡预设「%s」：got %s", la.Def.ID, p.Name, out.Brief())
			continue
		}
		if got := strings.Join(deviceLog(t), "\n"); got != device {
			t.Errorf("%s 卡预设「%s」：device received %q, want %q", la.Def.ID, p.Name, got, device)
		}
	}
	for name := range left {
		t.Errorf("%s 卡缺少预设「%s」", la.Def.ID, name)
	}
}

// resetDevice 清掉假设备上一轮的记事本：设备日志，以及按次序回放画面的计数器。
func resetDevice() {
	os.Remove(os.Getenv("FAKE_ADB_LOG"))
	os.Remove(os.Getenv("FAKE_ADB_COUNT"))
}

// formRun 模拟「表单预填默认值、用户补填其余参数后运行」：params 叠在卡片默认值之上。
func formRun(t *testing.T, la registry.LoadedAction, script string, params map[string]any) adbtest.Output {
	t.Helper()
	resetDevice()
	merged := adbtest.CardDefaults(la)
	for key, value := range params {
		merged[key] = value
	}
	return adbtest.RunCard(t, la, script, merged)
}

// with 是 base 再叠上一对键值（写用例时不必每个都把四个坐标抄一遍）。
func with(base map[string]any, key string, value any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	out[key] = value
	return out
}

// cardCase 是「卡片声明的某个参数取非默认值」的一次运行：设备应收到 device 那条命令，
// 结果码是 code（空即 OK），outputs.message 应包含 message（可空）。
type cardCase struct {
	param   string
	values  map[string]any
	code    string
	device  string
	message string
}

// checkParams 逐个验证卡片声明的参数名真能驱动 handler：取非默认值后，外部行为必须跟着变。
// 参数名写错时 handler 会静默取默认值，这类错只有取一个与默认不同的值才照得出来。
// elsewhere 是由调用方另行断言（如看耗时）的参数名，只登记、不要求有用例。
func checkParams(t *testing.T, la registry.LoadedAction, script string, cases []cardCase, elsewhere ...string) {
	t.Helper()
	declared := map[string]bool{}
	for _, spec := range la.Def.Params {
		declared[spec.ID] = true
	}
	for _, c := range cases {
		if !declared[c.param] {
			t.Errorf("%s 卡没有声明参数 %s", la.Def.ID, c.param)
			continue
		}
		delete(declared, c.param)
		resetDevice()
		out := formRun(t, la, script, c.values)
		code := c.code
		if code == "" {
			code = adb.CodeOK
		}
		if out.Result.Outputs["code"] != code || out.Result.ExitCode != adb.ExitCodeFor(code) {
			t.Errorf("%s=%v：want %s, got %s", c.param, c.values[c.param], code, out.Brief())
			continue
		}
		if c.device != "" {
			if got := strings.Join(deviceLog(t), "\n"); got != c.device {
				t.Errorf("%s=%v：device received %q, want %q", c.param, c.values[c.param], got, c.device)
			}
		}
		if c.message != "" && !strings.Contains(out.Result.Outputs["message"], c.message) {
			t.Errorf("%s=%v：message %q should mention %q", c.param, c.values[c.param], out.Result.Outputs["message"], c.message)
		}
	}
	for _, id := range elsewhere {
		delete(declared, id)
	}
	for id := range declared {
		t.Errorf("%s 卡的参数 %s 没有用例：取非默认值验证它能驱动 handler", la.Def.ID, id)
	}
}

// wantWait 断言带 WAIT_AFTER_MS 的动作真的等了这么久才交回：参数名写错会退回 handler
// 默认值（swipe 0ms / scroll 400ms），都短于这里给的 600ms。
func wantWait(t *testing.T, out adbtest.Output) {
	t.Helper()
	if out.Result.Outputs["code"] != adb.CodeOK || out.Result.Duration < 600*time.Millisecond {
		t.Errorf("WAIT_AFTER_MS=600：got %s after %v", out.Brief(), out.Result.Duration)
	}
}

func TestTapCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-tap")
	script := fakeDevice(t)
	checkPresets(t, la, "tap", script, map[string]string{
		"点屏幕中心（1920×1080）": "input tap 960 540",
		"长按屏幕中心 1 秒":       "input swipe 960 540 960 540 1000",
	})
	point := map[string]any{"X": "100", "Y": "200"}
	checkParams(t, la, script, []cardCase{
		{"X", with(point, "X", "110"), "", "input tap 110 200", ""},
		{"Y", with(point, "Y", "210"), "", "input tap 100 210", ""},
		{"DURATION_MS", with(point, "DURATION_MS", "700"), "", "input swipe 100 200 100 200 700", ""},
	})
}

func TestTapTextCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-tap-text")
	// 「PHONELINK」不精确匹配会同时命中标题与「注入 PHONELINK 热词」，所以预设都开了精确匹配
	checkPresets(t, la, "tap-text", fakeDevice(t, adbtest.DumpsXML(injectScreen)...), map[string]string{
		"PHONELINK":       "input tap 220 110",
		"注入 PHONELINK 热词": "input tap 1720 110",
		"注入":              "input tap 1720 250",
	})

	// 间隔比时限长：只读一轮就到点，超时原因里的时限与轮数同时照出 TIMEOUT_S 与 POLL_INTERVAL_S
	slow := map[string]any{"TEXT": "没有的", "TIMEOUT_S": "3", "POLL_INTERVAL_S": "5"}
	checkParams(t, la, fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...), []cardCase{
		{"TEXT", map[string]any{"TEXT": "系统设置", "EXACT": "true"}, "", "input tap 320 390", ""},
		// 精确匹配后只剩「设置」一个；不精确时它还会命中「系统设置」（见下面 INDEX 的用例）
		{"EXACT", map[string]any{"TEXT": "设置", "EXACT": "true"}, "", "input tap 1740 110", ""},
		{"INDEX", map[string]any{"TEXT": "设置", "INDEX": "2"}, "", "input tap 320 390", ""},
		{"TIMEOUT_S", slow, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
		{"POLL_INTERVAL_S", slow, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
	})
}

func TestSwipeCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-swipe")
	script := fakeDevice(t)
	checkPresets(t, la, "swipe", script, map[string]string{
		"手指上滑半屏（看下面的内容）": "input swipe 960 810 960 270 300",
		"手指下滑半屏（回到上面）":   "input swipe 960 270 960 810 300",
		"手指左滑半屏":         "input swipe 1440 540 480 540 300",
		"手指右滑半屏":         "input swipe 480 540 1440 540 300",
	})
	corners := map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400"}
	checkParams(t, la, script, []cardCase{
		{"X1", with(corners, "X1", "110"), "", "input swipe 110 200 300 400 300", ""},
		{"Y1", with(corners, "Y1", "210"), "", "input swipe 100 210 300 400 300", ""},
		{"X2", with(corners, "X2", "310"), "", "input swipe 100 200 310 400 300", ""},
		{"Y2", with(corners, "Y2", "410"), "", "input swipe 100 200 300 410 300", ""},
		{"DURATION_MS", with(corners, "DURATION_MS", "700"), "", "input swipe 100 200 300 400 700", ""},
	}, "WAIT_AFTER_MS")
	wantWait(t, formRun(t, la, script, with(corners, "WAIT_AFTER_MS", "600")))
}

func TestScrollCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-scroll")
	script := fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...)
	checkPresets(t, la, "scroll", script, map[string]string{
		"向下翻半屏": "input swipe 960 810 960 270 300",
		"向上翻半屏": "input swipe 960 270 960 810 300",
		"向左翻半屏": "input swipe 480 540 1440 540 300",
		"向右翻半屏": "input swipe 1440 540 480 540 300",
	})

	// 表单默认值直接运行：向下翻半屏
	out := formRun(t, la, script, nil)
	if out.Result.Outputs["code"] != adb.CodeOK || strings.Join(deviceLog(t), "\n") != "input swipe 960 810 960 270 300" {
		t.Errorf("表单默认值：got %s device=%q", out.Brief(), deviceLog(t))
	}

	// 行程、时长看手势；等待看耗时
	nowait := map[string]any{"WAIT_AFTER_MS": "0"}
	checkParams(t, la, script, []cardCase{
		{"DIRECTION", with(nowait, "DIRECTION", "right"), "", "input swipe 1440 540 480 540 300", ""},
		{"DISTANCE_RATIO", with(nowait, "DISTANCE_RATIO", "0.25"), "", "input swipe 960 675 960 405 300", ""},
		{"DURATION_MS", with(nowait, "DURATION_MS", "700"), "", "input swipe 960 810 960 270 700", ""},
	}, "WAIT_AFTER_MS")
	wantWait(t, formRun(t, la, script, map[string]any{"WAIT_AFTER_MS": "600"}))
}

func TestKeyeventCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-keyevent")

	// 表单默认值直接运行：默认具名键 home，outputs 回带解析出的键码
	out := formRun(t, la, fakeDevice(t), nil)
	if out.Result.Outputs["code"] != adb.CodeOK || out.Result.Outputs["keycode"] != "3" ||
		strings.Join(deviceLog(t), "\n") != "input keyevent 3" {
		t.Errorf("表单默认值：got %s device=%q", out.Brief(), deviceLog(t))
	}

	// 预设全是具名键：设备收到的是各自的键码
	checkPresets(t, la, "press-key", fakeDevice(t), map[string]string{
		"HOME":      "input keyevent 3",
		"BACK":      "input keyevent 4",
		"MENU":      "input keyevent 82",
		"POWER":     "input keyevent 26",
		"音量+":       "input keyevent 24",
		"音量-":       "input keyevent 25",
		"语音":        "input keyevent 231",
		"播放":        "input keyevent 126",
		"播放/暂停":     "input keyevent 85",
		"回车（ENTER）": "input keyevent 66",
		"最近任务":      "input keyevent 187",
		"通知栏":       "input keyevent 83",
	})
	checkParams(t, la, fakeDevice(t), []cardCase{
		// 键码数字通道保留：纯数字一律按键码解释
		{"KEYCODE", map[string]any{"KEYCODE": "82"}, "", "input keyevent 82", ""},
	})
}

func TestLaunchAppCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-launch-app")
	script := fakeDevice(t, installed()...)
	launch := func(pkg string) string {
		return "pm path " + pkg + "\nmonkey -p " + pkg + " -c android.intent.category.LAUNCHER 1"
	}

	// 表单默认值直接运行：拉起默认包
	out := formRun(t, la, script, nil)
	if out.Result.Outputs["code"] != adb.CodeOK || strings.Join(deviceLog(t), "\n") != launch("com.baidu.che.codriver") {
		t.Errorf("表单默认值：got %s device=%q", out.Brief(), deviceLog(t))
	}
	checkPresets(t, la, "launch-app", script, map[string]string{
		"语音":   launch("com.baidu.che.codriver"),
		"系统设置": launch("com.android.settings"),
	})
	checkParams(t, la, script, []cardCase{
		{"PACKAGE", map[string]any{"PACKAGE": "com.example.app"}, "", launch("com.example.app"), ""},
	})
}

// ---------- 等待 / 滚动查找

func TestWaitForTextCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-wait-for-text")
	inject := fakeDevice(t, adbtest.DumpsXML(injectScreen)...)
	checkPresets(t, la, "wait-for-text", inject, map[string]string{
		"注入 PHONELINK 热词": "",
	})

	// 间隔比时限长：只读一轮就到点，超时原因里的时限与轮数同时照出 TIMEOUT_S 与 POLL_INTERVAL_S
	slow := map[string]any{"TEXT": "没有的", "TIMEOUT_S": "3", "POLL_INTERVAL_S": "5"}
	checkParams(t, la, inject, []cardCase{
		{"TEXT", map[string]any{"TEXT": "注入", "EXACT": "true"}, "", "", "「注入」已出现"},
		// 「PHONELINK 热词」是「注入 PHONELINK 热词」的一部分：默认的包含匹配等得到，精确匹配等不到
		{"EXACT", map[string]any{"TEXT": "PHONELINK 热词", "EXACT": "true", "TIMEOUT_S": "3", "POLL_INTERVAL_S": "0.1"},
			adb.CodeTimeout, "", "「PHONELINK 热词」"},
		{"TIMEOUT_S", slow, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
		{"POLL_INTERVAL_S", slow, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
	})
}

func TestWaitForAppCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-wait-for-app")
	// 三块屏各有一个应用在前台：两个预设的包都在，第三个留给 PACKAGE 的用例
	script := fakeDevice(t, activitySteps(activityDump(
		"com.baidu.che.codriver/.DebugActivity", "com.android.settings/.Settings", "com.example.app/.Main"))...)
	checkPresets(t, la, "wait-for-app", script, map[string]string{
		"语音":   "",
		"系统设置": "",
	})

	// 等一个不在前台的包，间隔比时限长：只读一轮就到点
	absent := map[string]any{"PACKAGE": "com.not.installed", "TIMEOUT_S": "3", "POLL_INTERVAL_S": "5"}
	checkParams(t, la, script, []cardCase{
		{"PACKAGE", map[string]any{"PACKAGE": "com.example.app"}, "", "", "com.example.app/.Main"},
		{"TIMEOUT_S", absent, adb.CodeTimeout, "", "时限 3s，共 1 轮"},
		{"POLL_INTERVAL_S", absent, adb.CodeTimeout, "", "时限 3s，共 1 轮"},
	})
}

func TestWaitStableCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-wait-stable")
	still := fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...)

	// 表单默认值直接运行：静止画面读到第二帧、满 800ms 静默即稳定
	out := formRun(t, la, still, nil)
	if out.Result.Outputs["code"] != adb.CodeOK || !strings.Contains(out.Result.Outputs["message"], "要求 800ms") {
		t.Errorf("表单默认值：got %s", out.Brief())
	}
	checkPresets(t, la, "wait-stable", still, map[string]string{
		"默认（最多等 15 秒）":  "",
		"慢设备（最多等 60 秒）": "",
	})

	// 间隔比时限长：只读一帧就到点，超时原因里的时限与轮数同时照出 TIMEOUT_S 与 POLL_INTERVAL_S
	oneRound := map[string]any{"TIMEOUT_S": "3", "POLL_INTERVAL_S": "5"}
	checkParams(t, la, still, []cardCase{
		{"TIMEOUT_S", oneRound, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
		{"POLL_INTERVAL_S", oneRound, adb.CodeTimeout, "", "时限 3s，共 1 轮读屏"},
		// 静默期要满 10s：3 秒的时限里等不满，原因说明差多少（默认 800ms 早就判稳定了）
		{"QUIET_MS", map[string]any{"QUIET_MS": "10000", "TIMEOUT_S": "3", "POLL_INTERVAL_S": "0.1"},
			adb.CodeTimeout, "", "没满 10s"},
	})
}

func TestScrollUntilCard(t *testing.T) {
	la := adbtest.LoadCard(t, "adb-scroll-until")
	// 目标在第二屏：读 → 滑 → 读到目标即停；不给目标是找边，再滑一次、画面没变即到边
	script := fakeDevice(t, screenSteps(pageOne, pageThree, pageThree)...)
	up := "input swipe 960 270 960 810 300"
	checkPresets(t, la, "scroll-until", script, map[string]string{
		"滚到最顶端": strings.Join([]string{up, up}, "\n"),
		"滚到最底端": strings.Join([]string{halfDown, halfDown}, "\n"),
	})

	// 其余参数都带着目标、滑完不等：一次滑动就命中，手势与次数一眼可比
	find := map[string]any{"TARGET_TEXT": "目标", "WAIT_AFTER_SWIPE_MS": "0"}
	checkParams(t, la, script, []cardCase{
		{"DIRECTION", with(find, "DIRECTION", "right"), "", "input swipe 1440 540 480 540 300", ""},
		{"TARGET_TEXT", map[string]any{"WAIT_AFTER_SWIPE_MS": "0"}, "", strings.Join([]string{halfDown, halfDown}, "\n"), "已到边"},
		{"MAX_SWIPES", map[string]any{"WAIT_AFTER_SWIPE_MS": "0", "MAX_SWIPES": "1"}, adb.CodeTimeout, halfDown, "已滑 1 次"},
		{"DISTANCE_RATIO", with(find, "DISTANCE_RATIO", "0.25"), "", "input swipe 960 675 960 405 300", ""},
		{"DURATION_MS", with(find, "DURATION_MS", "700"), "", "input swipe 960 810 960 270 700", ""},
	}, "WAIT_AFTER_SWIPE_MS")

	// 滑完等 2 秒再读屏：一次读屏加一次滑动要不了这么久，耗时只能来自这一次等待
	out := formRun(t, la, script, with(find, "WAIT_AFTER_SWIPE_MS", "2000"))
	if out.Result.Outputs["code"] != adb.CodeOK || out.Result.Duration < 2000*time.Millisecond ||
		strings.Join(deviceLog(t), "\n") != halfDown {
		t.Errorf("WAIT_AFTER_SWIPE_MS=2000：got %s device=%q", out.Brief(), deviceLog(t))
	}
}
