package interact

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

// 触手 handler 的端到端用例经真实 ADBRunner + 登记表调用，adb 换成一台「假设备」：
// 收到的设备端命令（input / pm / monkey）逐条记进 FAKE_ADB_LOG，读屏按脚本回放。
// 断言的是外部行为——设备收到了什么手势、哪一轮停下、结果码与坐标。

// deviceEnv 备好假设备的记事本：设备端命令记进 FAKE_ADB_LOG，按次序回放的计数器在 FAKE_ADB_COUNT。
func deviceEnv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FAKE_ADB_LOG", filepath.Join(dir, "adb.log"))
	t.Setenv("FAKE_ADB_COUNT", filepath.Join(dir, "reads"))
}

// fakeDevice 造一台会记日志的假设备：input 子命令把设备端参数记进日志，其余行为由
// branches 决定（读屏、wm size、pm / monkey …）。
func fakeDevice(t *testing.T, branches ...string) string {
	t.Helper()
	deviceEnv(t)
	return adbtest.Script(append([]string{`  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG" ;;`}, branches...)...)
}

// deviceLog 读回假设备收到的设备端命令，一条一行。
func deviceLog(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv("FAKE_ADB_LOG"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// wantGestures 断言假设备收到的设备端命令恰好是 want（一条不多一条不少）。
func wantGestures(t *testing.T, want ...string) {
	t.Helper()
	got := deviceLog(t)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("device received %q, want %q", got, want)
	}
}

// wantCode 断言结果码，以及与之匹配的退出码（INVALID_PARAM 为 2，其余失败为 1，成功为 0）。
func wantCode(t *testing.T, out adbtest.Output, code string) {
	t.Helper()
	if out.Result.Outputs["code"] != code || out.Result.ExitCode != adb.ExitCodeFor(code) {
		t.Fatalf("want code %s (exit %d), got %s", code, adb.ExitCodeFor(code), out.Brief())
	}
}

// changingScreen 让假设备的前 readyAt-1 次读屏回放 loading，从第 readyAt 次起回放 ready：
// 界面在第 readyAt 次读屏时才变。轮数由回放脚本决定，不靠卡时间。
func changingScreen(loading, ready string, readyAt int) []string {
	return []string{
		`  uiautomator) echo "UI hierchary dumped to: /sdcard/window_dump.xml" ;;`,
		"  cat) n=$(cat \"$FAKE_ADB_COUNT\" 2>/dev/null); n=$((n + 1)); echo \"$n\" > \"$FAKE_ADB_COUNT\"\n" +
			"    if [ \"$n\" -ge " + strconv.Itoa(readyAt) + " ]; then cat <<'XML'\n" + ready + "\nXML\n" +
			"    else cat <<'XML'\n" + loading + "\nXML\n    fi ;;",
	}
}

// loadingScreen 是还没有目标的画面。
const loadingScreen = `<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]"><node index="0" class="android.widget.TextView" text="加载中…" bounds="[860,520][1060,600]"/></node></hierarchy>`

// ---------- tap

func TestTapSendsTapAtCoordinates(t *testing.T) {
	out := adbtest.Run(t, "tap", fakeDevice(t), map[string]any{"X": "100", "Y": "200"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input tap 100 200")
	// outputs 回带实际点的坐标，后续步骤可直接引用
	if out.Result.Outputs["target_x"] != "100" || out.Result.Outputs["target_y"] != "200" {
		t.Fatalf("outputs: x=%q y=%q", out.Result.Outputs["target_x"], out.Result.Outputs["target_y"])
	}
}

func TestTapLongPress(t *testing.T) {
	// 长按 = 原地滑动：起止同点、按时长
	out := adbtest.Run(t, "tap", fakeDevice(t), map[string]any{"X": "100", "Y": "200", "DURATION_MS": "800"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input swipe 100 200 100 200 800")
}

func TestTapRejectsBadCoordinates(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 X", map[string]any{"Y": "200"}, "X"},
		{"缺 Y", map[string]any{"X": "100"}, "Y"},
		{"X 为负", map[string]any{"X": "-1", "Y": "200"}, "X"},
		{"X 不是整数", map[string]any{"X": "1.5", "Y": "200"}, "X"},
		{"长按时长非正", map[string]any{"X": "100", "Y": "200", "DURATION_MS": "0"}, "DURATION_MS"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "tap", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
		wantGestures(t)
	}
}

func TestTapDeviceOffline(t *testing.T) {
	out := adbtest.Run(t, "tap", `echo "error: device offline" >&2; exit 1`, map[string]any{"X": "1", "Y": "2"})
	wantCode(t, out, adb.CodeDeviceOffline)
}

// ---------- tap-text

func TestTapTextTapsCenterOfMatchedElement(t *testing.T) {
	out := adbtest.Run(t, "tap-text", fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...),
		map[string]any{"TEXT": "设置", "EXACT": "true"})
	wantCode(t, out, adb.CodeOK)
	// 点的是元素的可见中心，不是包围盒左上角
	wantGestures(t, "input tap 1740 110")

	res := out.Result
	want := map[string]string{
		"target_text": "设置", "target_id": "el_02", "target_x": "1740", "target_y": "110", "matched_count": "1",
	}
	for key, value := range want {
		if res.Outputs[key] != value {
			t.Errorf("outputs.%s = %q, want %q", key, res.Outputs[key], value)
		}
	}
	if len(out.Stdout) != 1 || !strings.Contains(out.Stdout[0], "设置") || !strings.Contains(out.Stdout[0], "1740,110") {
		t.Fatalf("stdout = %q", out.Stdout)
	}
}

func TestTapTextWaitsUntilTextAppears(t *testing.T) {
	script := fakeDevice(t, changingScreen(loadingScreen, adbtest.DumpFixture, 3)...)
	out := adbtest.Run(t, "tap-text", script,
		map[string]any{"TEXT": "设置", "EXACT": "true", "TIMEOUT_S": "30", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input tap 1740 110")
	// 前两轮没等到：每轮一行进度，第 3 轮命中即点
	if len(out.Progress) != 2 || !strings.Contains(out.Progress[1], "第 2 轮") {
		t.Fatalf("progress = %q", out.Progress)
	}
}

func TestTapTextAmbiguousWithoutIndex(t *testing.T) {
	// 「设置」同时命中「设置」与「系统设置」：不给 INDEX 就不点，原因里列出候选
	dump := adbtest.DumpsXML(adbtest.DumpFixture)
	ambiguous := adbtest.Run(t, "tap-text", fakeDevice(t, dump...), map[string]any{"TEXT": "设置"})
	wantCode(t, ambiguous, adb.CodeAmbiguousTarget)
	for _, want := range []string{"el_02", "设置", "el_05", "系统设置", "INDEX"} {
		if !strings.Contains(ambiguous.Result.Outputs["message"], want) {
			t.Errorf("message %q should mention %q", ambiguous.Result.Outputs["message"], want)
		}
	}
	wantGestures(t)

	// 指定第几个命中（从 1 起）即可消歧
	second := adbtest.Run(t, "tap-text", fakeDevice(t, dump...), map[string]any{"TEXT": "设置", "INDEX": "2"})
	wantCode(t, second, adb.CodeOK)
	wantGestures(t, "input tap 320 390")
	if second.Result.Outputs["target_text"] != "系统设置" || second.Result.Outputs["matched_count"] != "2" {
		t.Fatalf("outputs: %v", second.Result.Outputs)
	}

	// 精确匹配同理
	exact := adbtest.Run(t, "tap-text", fakeDevice(t, dump...), map[string]any{"TEXT": "设置", "EXACT": "true"})
	wantCode(t, exact, adb.CodeOK)
	wantGestures(t, "input tap 1740 110")
}

func TestTapTextTimesOutWithoutTouchingScreen(t *testing.T) {
	out := adbtest.Run(t, "tap-text", fakeDevice(t, adbtest.DumpsXML(loadingScreen)...),
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "2", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeTimeout)
	// 失败时 stderr 只有一行可读原因
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "「设置」") || !strings.Contains(out.Stderr[0], "超时") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	wantGestures(t)
}

func TestTapTextUnreadableScreenIsADBError(t *testing.T) {
	// 一轮都读不成不是「没出现」：是读屏本身坏了
	out := adbtest.Run(t, "tap-text", fakeDevice(t, `  uiautomator) echo "ERROR: could not get idle state." ;;`),
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "2", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeADBError)
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "idle") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	wantGestures(t)
}

func TestTapTextHungReadDoesNotStretchTimeout(t *testing.T) {
	// 读屏卡死：这一轮到 TIMEOUT_S 就放手，不拖到 command.timeout
	out := adbtest.Run(t, "tap-text", fakeDevice(t, `  uiautomator) sleep 5 ;;`),
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "0.3", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeADBError)
	if !strings.Contains(out.Result.Outputs["message"], "拖到时限") || out.Result.Duration > 3*time.Second {
		t.Fatalf("got %s after %v", out.Brief(), out.Result.Duration)
	}
}

func TestTapTextHonoursActionTimeout(t *testing.T) {
	// TIMEOUT_S 比动作超时长：以动作为准，仍是 TIMEOUT，原因注明动作超时先到期
	r := adbtest.Runner(t, "tap-text", fakeDevice(t, adbtest.DumpsXML(loadingScreen)...))
	r.Timeout = 300 * time.Millisecond
	out := adbtest.Capture(t, r, adbtest.WithSerial(map[string]any{"TEXT": "设置", "TIMEOUT_S": "30", "POLL_INTERVAL_S": "0.05"}))
	// 退出码沿用既有超时语义（-1），结果码仍是 TIMEOUT
	if out.Result.ExitCode != -1 || out.Result.Outputs["code"] != adb.CodeTimeout ||
		!strings.Contains(out.Result.Outputs["message"], "动作超时先到期") {
		t.Fatalf("got %s", out.Brief())
	}
}

func TestTapTextRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 TEXT", map[string]any{}, "TEXT"},
		{"INDEX 小于 1", map[string]any{"TEXT": "设置", "INDEX": "0"}, "INDEX"},
		{"TIMEOUT_S 非正", map[string]any{"TEXT": "设置", "TIMEOUT_S": "0"}, "TIMEOUT_S"},
		{"POLL_INTERVAL_S 不是数字", map[string]any{"TEXT": "设置", "POLL_INTERVAL_S": "fast"}, "POLL_INTERVAL_S"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "tap-text", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
		wantGestures(t)
	}
}

// ---------- swipe

func TestSwipeSendsGestureWithDuration(t *testing.T) {
	out := adbtest.Run(t, "swipe", fakeDevice(t),
		map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400", "DURATION_MS": "500"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input swipe 100 200 300 400 500")
}

func TestSwipeDefaultsDurationTo300ms(t *testing.T) {
	out := adbtest.Run(t, "swipe", fakeDevice(t), map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input swipe 100 200 300 400 300")
}

func TestSwipeWaitsAfterwards(t *testing.T) {
	// WAIT_AFTER_MS：滑完等界面安定再交回，后续步骤读到的才是滑完的画面
	out := adbtest.Run(t, "swipe", fakeDevice(t),
		map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400", "WAIT_AFTER_MS": "400"})
	wantCode(t, out, adb.CodeOK)
	if out.Result.Duration < 400*time.Millisecond {
		t.Fatalf("returned after %v, before WAIT_AFTER_MS elapsed", out.Result.Duration)
	}
}

func TestSwipeRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 X2", map[string]any{"X1": "100", "Y1": "200", "Y2": "400"}, "X2"},
		{"X1 不是整数", map[string]any{"X1": "left", "Y1": "200", "X2": "300", "Y2": "400"}, "X1"},
		{"时长非正", map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400", "DURATION_MS": "0"}, "DURATION_MS"},
		{"等待为负", map[string]any{"X1": "100", "Y1": "200", "X2": "300", "Y2": "400", "WAIT_AFTER_MS": "-5"}, "WAIT_AFTER_MS"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "swipe", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
		wantGestures(t)
	}
}

// ---------- scroll

// DIRECTION 说的是页面内容往哪边走，手指滑动方向与之相反；行程 = 占比 × 视口对应边长，
// 起止点关于视口中心对称。
func TestScrollMovesFingerOppositeToContentDirection(t *testing.T) {
	cases := []struct{ direction, gesture string }{
		{"down", "input swipe 960 810 960 270 300"},
		{"up", "input swipe 960 270 960 810 300"},
		{"left", "input swipe 480 540 1440 540 300"},
		{"right", "input swipe 1440 540 480 540 300"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "scroll", fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...),
			map[string]any{"DIRECTION": c.direction, "WAIT_AFTER_MS": "0"})
		wantCode(t, out, adb.CodeOK)
		wantGestures(t, c.gesture)
	}
}

func TestScrollDistanceFollowsRatioAndScalesWithViewport(t *testing.T) {
	// 占比夹到 0.05–0.8：过小滑不动，过大起止点落到状态栏 / 导航栏上
	cases := []struct{ ratio, gesture string }{
		{"0.25", "input swipe 960 675 960 405 300"},
		{"9", "input swipe 960 972 960 108 300"},
		{"0.01", "input swipe 960 567 960 513 300"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "scroll", fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...),
			map[string]any{"DIRECTION": "down", "DISTANCE_RATIO": c.ratio, "WAIT_AFTER_MS": "0"})
		wantCode(t, out, adb.CodeOK)
		wantGestures(t, c.gesture)
	}

	// 画面在动读不到屏时视口回退 wm size：同一比例在 1280x720 上行程随之变短
	fallback := fakeDevice(t, `  uiautomator) echo "ERROR: could not get idle state." ;;`, `  wm) printf 'Physical size: 1280x720\n' ;;`)
	out := adbtest.Run(t, "scroll", fallback, map[string]any{"DIRECTION": "down", "WAIT_AFTER_MS": "0"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "input swipe 640 540 640 180 300")
}

func TestScrollWaitsForScreenToSettle(t *testing.T) {
	// 默认滑完等 400ms：列表的惯性滚动与重绘还没结束就读屏，读到的是半路画面
	out := adbtest.Run(t, "scroll", fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...), map[string]any{"DIRECTION": "down"})
	wantCode(t, out, adb.CodeOK)
	if out.Result.Duration < 400*time.Millisecond {
		t.Fatalf("returned after %v, before the default settle wait elapsed", out.Result.Duration)
	}
}

func TestScrollRejectsBadDirection(t *testing.T) {
	for _, params := range []map[string]any{{}, {"DIRECTION": "sideways"}} {
		out := adbtest.Run(t, "scroll", fakeDevice(t), params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], "DIRECTION") {
			t.Errorf("message %q should mention DIRECTION", out.Result.Outputs["message"])
		}
		wantGestures(t)
	}
}

// ---------- press-key

func TestPressKeyAcceptsNamedKeysAndCodes(t *testing.T) {
	// 具名键不区分大小写、可带 KEYCODE_ 前缀；纯数字一律按键码解释
	cases := []struct{ raw, code string }{
		{"back", "4"}, {"HOME", "3"}, {"Keycode_Enter", "66"}, {"tab", "61"}, {"del", "67"},
		{"volume_up", "24"}, {"voice_assist", "231"}, {"82", "82"}, {"3", "3"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "press-key", fakeDevice(t), map[string]any{"KEYCODE": c.raw})
		wantCode(t, out, adb.CodeOK)
		wantGestures(t, "input keyevent "+c.code)
		// outputs 回带解析出的键码
		if out.Result.Outputs["keycode"] != c.code {
			t.Errorf("KEYCODE=%s: outputs.keycode = %q, want %q", c.raw, out.Result.Outputs["keycode"], c.code)
		}
	}
}

func TestPressKeyRejectsUnknownKey(t *testing.T) {
	for _, params := range []map[string]any{{}, {"KEYCODE": "teleport"}, {"KEYCODE": "-1"}} {
		out := adbtest.Run(t, "press-key", fakeDevice(t), params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], "KEYCODE") {
			t.Errorf("message %q should mention KEYCODE", out.Result.Outputs["message"])
		}
		wantGestures(t)
	}
}

// ---------- launch-app

// installed 让假设备「装了」包：pm path 报出 APK 路径，monkey 注入启动意图成功。
func installed() []string {
	return []string{
		`  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "package:/data/app/~~XyZ/com.example.app-1/base.apk" ;;`,
		`  monkey) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "Events injected: 1" ;;`,
	}
}

func TestLaunchAppStartsLauncherIntent(t *testing.T) {
	// 只给包名：先确认装了，再经 monkey 拉起启动意图，不用预知 Activity 组件名
	out := adbtest.Run(t, "launch-app", fakeDevice(t, installed()...), map[string]any{"PACKAGE": "com.example.app"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, "pm path com.example.app", "monkey -p com.example.app -c android.intent.category.LAUNCHER 1")
}

func TestLaunchAppUninstalledPackageIsTargetNotFound(t *testing.T) {
	// 各版本 Android 对未安装的包说法不一：非零退出空输出，或退出 0 却没有路径
	cases := []struct{ name, pm string }{
		{"pm 报错退出", `  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; exit 1 ;;`},
		{"pm 成功但没有路径", `  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG" ;;`},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "launch-app", fakeDevice(t, c.pm), map[string]any{"PACKAGE": "com.example.app"})
		wantCode(t, out, adb.CodeTargetNotFound)
		if !strings.Contains(out.Result.Outputs["message"], "com.example.app") {
			t.Errorf("%s: message %q should name the package", c.name, out.Result.Outputs["message"])
		}
		// 没装就不必再尝试拉起
		wantGestures(t, "pm path com.example.app")
	}
}

func TestLaunchAppWithoutLauncherActivityIsTargetNotFound(t *testing.T) {
	// 装了但没有可启动入口（无 LAUNCHER Activity）：monkey 会明说 aborted
	script := fakeDevice(t,
		`  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "package:/data.app/com.example.app-1/base.apk" ;;`,
		`  monkey) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "No activities found to run, monkey aborted." >&2; exit 252 ;;`)
	out := adbtest.Run(t, "launch-app", script, map[string]any{"PACKAGE": "com.example.app"})
	wantCode(t, out, adb.CodeTargetNotFound)
}

func TestLaunchAppReportsDeviceOffline(t *testing.T) {
	out := adbtest.Run(t, "launch-app", fakeDevice(t, `  pm) echo "error: device offline" >&2; exit 1 ;;`),
		map[string]any{"PACKAGE": "com.example.app"})
	wantCode(t, out, adb.CodeDeviceOffline)
}

func TestLaunchAppRequiresPackage(t *testing.T) {
	out := adbtest.Run(t, "launch-app", fakeDevice(t, installed()...), map[string]any{})
	wantCode(t, out, adb.CodeInvalidParam)
	wantGestures(t)
}
