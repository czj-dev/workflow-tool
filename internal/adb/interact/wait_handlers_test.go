package interact

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

// 等待与滚动查找 handler 的端到端用例：经真实 ADBRunner + 登记表调用，adb 换成假设备。
// 画面与前台按调用次序回放，所以「第 3 次读屏才出现」「滑两次才找到」都是确定的，不靠卡时间。
//
// 时限要给读屏留余量：读一帧要连起 3 个 adb 进程，Go 跑在 Rosetta 下这类慢环境里一次要一两百
// 毫秒。要「读成屏再超时」的用例 TIMEOUT_S 至少给到 1.5s，否则一轮读屏就被时限切断，判成的是
// 读屏拖到时限（ADB_ERROR）而不是 TIMEOUT。

// wantOutputs 断言 outputs 里的这些键值。
func wantOutputs(t *testing.T, out adbtest.Output, want map[string]string) {
	t.Helper()
	for key, value := range want {
		if out.Result.Outputs[key] != value {
			t.Errorf("outputs.%s = %q, want %q", key, out.Result.Outputs[key], value)
		}
	}
}

// wantStdout 断言成功时 stdout 恰好一行，且包含 want。
func wantStdout(t *testing.T, out adbtest.Output, want string) {
	t.Helper()
	if len(out.Stdout) != 1 || !strings.Contains(out.Stdout[0], want) {
		t.Errorf("stdout = %q, want one line mentioning %q", out.Stdout, want)
	}
}

// countedBranch 让假设备对第 cmd 条命令按调用次序分流的开头：第 n 次调用进入分支 n，
// 超过 steps 步后重复最后一步。
func countedBranch(cmd string, steps int) string {
	last := strconv.Itoa(steps)
	return "  " + cmd + `) n=$(cat "$FAKE_ADB_COUNT" 2>/dev/null); n=$((n + 1)); echo "$n" > "$FAKE_ADB_COUNT"` + "\n" +
		`    if [ "$n" -gt ` + last + " ]; then n=" + last + `; fi` + "\n" +
		"    case \"$n\" in\n"
}

// screenSteps 让假设备按读屏次序回放一段序列：第 n 次读屏按 steps[n-1]——一段 XML 是读到的
// 画面，以 ! 开头表示这一次读不成（后面是 uiautomator 的那句 ERROR）；放完后重复最后一步。
func screenSteps(steps ...string) []string {
	var b strings.Builder
	b.WriteString(`  uiautomator) echo "UI hierchary dumped to: /sdcard/window_dump.xml" ;;` + "\n")
	b.WriteString(countedBranch("cat", len(steps)))
	for i, step := range steps {
		fmt.Fprintf(&b, "      %d) ", i+1)
		if strings.HasPrefix(step, "!") {
			fmt.Fprintf(&b, "echo %q ;;\n", "ERROR: "+strings.TrimPrefix(step, "!"))
			continue
		}
		b.WriteString("cat <<'XML'\n" + step + "\nXML\n      ;;\n")
	}
	b.WriteString("    esac ;;")
	return []string{b.String()}
}

// activitySteps 让假设备按调用次序回放 dumpsys activity activities 的输出：第 n 次调用给
// dumps[n-1]（各块屏的 topResumedActivity 行），放完后重复最后一段。
func activitySteps(dumps ...string) []string {
	var b strings.Builder
	b.WriteString(countedBranch("dumpsys", len(dumps)))
	for i, dump := range dumps {
		fmt.Fprintf(&b, "      %d) cat <<'DUMP'\n%s\nDUMP\n      ;;\n", i+1, dump)
	}
	b.WriteString("    esac ;;")
	return []string{b.String()}
}

// listPage 是一页列表：texts 每项一行（视口 1920x1080）。
func listPage(texts ...string) string {
	var b strings.Builder
	b.WriteString(`<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]">`)
	b.WriteString(`<node index="0" class="androidx.recyclerview.widget.RecyclerView" scrollable="true" bounds="[0,0][1920,1080]">`)
	for i, text := range texts {
		fmt.Fprintf(&b, `<node index="%d" class="android.widget.TextView" text="%s" bounds="[40,%d][600,%d]"/>`, i, text, 40+i*100, 140+i*100)
	}
	b.WriteString(`</node></node></hierarchy>`)
	return b.String()
}

// emptyScreen 是一帧空树：屏幕上没有可感知的元素。
const emptyScreen = `<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" bounds="[0,0][1920,1080]"/></hierarchy>`

// ---------- wait-for-text

func TestWaitForTextStopsWhenTextAppears(t *testing.T) {
	script := fakeDevice(t, changingScreen(loadingScreen, adbtest.DumpFixture, 3)...)
	out := adbtest.Run(t, "wait-for-text", script,
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "10", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeOK)
	// 只是等，不碰屏幕
	wantGestures(t)
	// 前两轮没等到：每轮一行进度
	if len(out.Progress) != 2 || !strings.Contains(out.Progress[1], "第 2 轮") {
		t.Fatalf("progress = %q", out.Progress)
	}
	// 问的是「出现了没」：出现多处也算等到，坐标取第一个，elements 列出全部命中
	wantOutputs(t, out, map[string]string{
		"matched_count": "2", "target_text": "设置", "target_id": "el_02", "target_x": "1740", "target_y": "110",
	})
	for _, want := range []string{"设置", "系统设置"} {
		if !strings.Contains(out.Result.Outputs["elements"], want) {
			t.Errorf("elements = %q, want it to list %q too", out.Result.Outputs["elements"], want)
		}
	}
	wantStdout(t, out, "「设置」已出现")
}

func TestWaitForTextTimesOutWithoutTouchingScreen(t *testing.T) {
	out := adbtest.Run(t, "wait-for-text", fakeDevice(t, adbtest.DumpsXML(loadingScreen)...),
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeTimeout)
	// 失败时 stderr 只有一行可读原因
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "「设置」") || !strings.Contains(out.Stderr[0], "超时") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	// 失败时尽力带出最后一帧的元素摘要，方便看出屏幕上当时有什么
	if !strings.Contains(out.Result.Outputs["elements"], "加载中…") {
		t.Errorf("elements = %q, want the last frame's elements", out.Result.Outputs["elements"])
	}
	wantGestures(t)
}

func TestWaitForTextUnreadableScreenIsADBError(t *testing.T) {
	// 一轮都读不成不是「没出现」：是读屏本身坏了
	out := adbtest.Run(t, "wait-for-text", fakeDevice(t, `  uiautomator) echo "ERROR: could not get idle state." ;;`),
		map[string]any{"TEXT": "设置", "TIMEOUT_S": "1", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeADBError)
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "idle") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	wantGestures(t)
}

func TestWaitForTextRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 TEXT", map[string]any{}, "TEXT"},
		{"TIMEOUT_S 非正", map[string]any{"TEXT": "设置", "TIMEOUT_S": "0"}, "TIMEOUT_S"},
		{"POLL_INTERVAL_S 不是数字", map[string]any{"TEXT": "设置", "POLL_INTERVAL_S": "fast"}, "POLL_INTERVAL_S"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "wait-for-text", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
		wantGestures(t)
	}
}

// ---------- wait-for-app

func TestWaitForAppStopsWhenPackageReachesForeground(t *testing.T) {
	launcher := activityDump("com.tinnove.launcher/.WallpaperActivity")
	script := fakeDevice(t, activitySteps(launcher, launcher, activityDump("com.baidu.che.codriver/.DebugActivity"))...)
	out := adbtest.Run(t, "wait-for-app", script,
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": "10", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t)
	// 前两轮还在桌面上：每轮一行进度，点名当时的前台
	if len(out.Progress) != 2 || !strings.Contains(out.Progress[1], "com.tinnove.launcher") {
		t.Fatalf("progress = %q", out.Progress)
	}
	wantStdout(t, out, "com.baidu.che.codriver 已在前台")
}

func TestWaitForAppMatchesAnyDisplay(t *testing.T) {
	// 多屏车机：应用在副屏（display 8）上到前台也算
	script := fakeDevice(t, activitySteps(activityDump("com.tinnove.launcher/.WallpaperActivity", "com.baidu.che.codriver/.DebugActivity"))...)
	out := adbtest.Run(t, "wait-for-app", script,
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": "10", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeOK)
	if len(out.Progress) != 0 {
		t.Fatalf("should stop on the first round, progress = %q", out.Progress)
	}
}

func TestWaitForAppTimesOutNamingForegroundApps(t *testing.T) {
	script := fakeDevice(t, activitySteps(activityDump("com.tinnove.launcher/.WallpaperActivity"))...)
	out := adbtest.Run(t, "wait-for-app", script,
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": "1", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeTimeout)
	// 原因点名卡在哪个应用里
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "com.tinnove.launcher/.WallpaperActivity") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	wantGestures(t)
}

// 不给 POLL_INTERVAL_S：默认每 0.5s 读一次（从超时原因里的轮数照出来）。时限取「两轮间隔
// 共 1s，再加一轮读屏的余量」，恰好在第 3 轮后到点——间隔若是 1s 就只有 2 轮，0.25s 就有 6 轮
// 以上。余量按这台机器起一次假 adb 的实测开销给：读屏慢的环境（Go 跑在 Rosetta 下）上，
// 每轮自己的耗时才不会被算进去串了轮数。
func TestWaitForAppPollsEveryHalfSecondByDefault(t *testing.T) {
	script := fakeDevice(t, activitySteps(activityDump())...)
	probe := adbtest.Run(t, "press-key", script, map[string]any{"KEYCODE": "back"})
	timeout := (1500*time.Millisecond + probe.Result.Duration).Round(time.Millisecond)
	out := adbtest.Run(t, "wait-for-app", script,
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": strconv.FormatFloat(timeout.Seconds(), 'f', 3, 64)})
	wantCode(t, out, adb.CodeTimeout)
	for _, want := range []string{"时限 " + secs(timeout), "共 3 轮", "没解析到前台 Activity"} {
		if !strings.Contains(out.Result.Outputs["message"], want) {
			t.Errorf("message %q should mention %q", out.Result.Outputs["message"], want)
		}
	}
}

func TestWaitForAppReportsDeviceOffline(t *testing.T) {
	out := adbtest.Run(t, "wait-for-app", fakeDevice(t, `  dumpsys) echo "error: device offline" >&2; exit 1 ;;`),
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": "10", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeDeviceOffline)
}

func TestWaitForAppUnreadableForegroundIsADBError(t *testing.T) {
	out := adbtest.Run(t, "wait-for-app", fakeDevice(t, `  dumpsys) echo "Can't find service: activity" >&2; exit 1 ;;`),
		map[string]any{"PACKAGE": "com.baidu.che.codriver", "TIMEOUT_S": "1", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeADBError)
}

func TestWaitForAppRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 PACKAGE", map[string]any{}, "PACKAGE"},
		{"TIMEOUT_S 非正", map[string]any{"PACKAGE": "com.example.app", "TIMEOUT_S": "0"}, "TIMEOUT_S"},
		{"POLL_INTERVAL_S 不是数字", map[string]any{"PACKAGE": "com.example.app", "POLL_INTERVAL_S": "fast"}, "POLL_INTERVAL_S"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "wait-for-app", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
	}
}

// ---------- wait-stable

func TestWaitStableReturnsOnceScreenHoldsStill(t *testing.T) {
	ready := adbtest.DumpFixture
	script := fakeDevice(t, screenSteps(loadingScreen, loadingScreen, ready, ready, ready, ready, ready, ready, ready)...)
	out := adbtest.Run(t, "wait-stable", script,
		map[string]any{"TIMEOUT_S": "10", "QUIET_MS": "300", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t)
	// 加载中那两轮之后才静止：第 3 轮起读到静止画面，再读到第二帧、且距第一帧满 300ms 才算稳定
	if len(out.Progress) < 4 {
		t.Fatalf("settled too early: progress = %q", out.Progress)
	}
	if !strings.Contains(out.Result.Outputs["elements"], "设置") {
		t.Errorf("elements = %q, want the frame it settled on", out.Result.Outputs["elements"])
	}
	wantStdout(t, out, "界面已稳定")
	// 实测的静止时长只印到 0.1s：进度行与成功行一个写法
	wantQuietTenth(t, out.Result.Outputs["message"])
	for _, line := range out.Progress {
		if strings.Contains(line, "画面已连续") {
			wantQuietTenth(t, line)
		}
	}
}

// quietSpan 抠出一行里印出来的实测静止时长（「画面已连续 2.7s」「画面连续 2.7s」「只静止了
// 2.7s」）；quietTenth 是它该有的样子：只到 0.1s。真机上一轮读屏带纳秒余数，原样印是「画面连续
// 2.709092166s 未变」这样的噪声。配置进去的时限、静默期不是实测值，照原样印。
var (
	quietSpan  = regexp.MustCompile(`(?:画面已连续|画面连续|只静止了) [0-9.]+s`)
	quietTenth = regexp.MustCompile(`^(?:画面已连续|画面连续|只静止了) [0-9]+(\.[0-9])?s$`)
)

// wantQuietTenth 断言 line 里的实测静止时长只印到 0.1s。
func wantQuietTenth(t *testing.T, line string) {
	t.Helper()
	span := quietSpan.FindString(line)
	if span == "" {
		t.Errorf("%q 里没有实测静止时长", line)
		return
	}
	if !quietTenth.MatchString(span) {
		t.Errorf("实测静止时长只印到 0.1s：%q", line)
	}
}

// 静默期比时限还长：到点原因说画面静止了多久、差多少；实测时长同样只印到 0.1s。
func TestWaitStableTimesOutBeforeQuietPeriodElapses(t *testing.T) {
	out := adbtest.Run(t, "wait-stable", fakeDevice(t, adbtest.DumpsXML(adbtest.DumpFixture)...),
		map[string]any{"TIMEOUT_S": "1.5", "QUIET_MS": "10000", "POLL_INTERVAL_S": "0.1"})
	wantCode(t, out, adb.CodeTimeout)
	for _, want := range []string{"只静止了 ", "，没满 10s"} {
		if !strings.Contains(out.Result.Outputs["message"], want) {
			t.Fatalf("message %q should mention %q", out.Result.Outputs["message"], want)
		}
	}
	wantQuietTenth(t, out.Result.Outputs["message"])
	wantGestures(t)
}

func TestWaitStableNeverSettlesOnEmptyScreen(t *testing.T) {
	out := adbtest.Run(t, "wait-stable", fakeDevice(t, screenSteps(emptyScreen)...),
		map[string]any{"TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.05"})
	wantCode(t, out, adb.CodeTimeout)
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "空树") {
		t.Fatalf("stderr = %q", out.Stderr)
	}
}

func TestWaitStableTimesOutWhileScreenKeepsChanging(t *testing.T) {
	// 动画没停：每次读屏内容都不一样
	var steps []string
	for i := range 30 {
		steps = append(steps, listPage(fmt.Sprintf("进度 %d%%", i+1)))
	}
	out := adbtest.Run(t, "wait-stable", fakeDevice(t, screenSteps(steps...)...),
		map[string]any{"TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.05", "QUIET_MS": "300"})
	wantCode(t, out, adb.CodeTimeout)
	if !strings.Contains(out.Result.Outputs["message"], "一直在变") {
		t.Errorf("message %q should say the screen kept changing", out.Result.Outputs["message"])
	}
}

func TestWaitStableRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"QUIET_MS 非正", map[string]any{"QUIET_MS": "0"}, "QUIET_MS"},
		{"TIMEOUT_S 非正", map[string]any{"TIMEOUT_S": "0"}, "TIMEOUT_S"},
		{"POLL_INTERVAL_S 不是数字", map[string]any{"POLL_INTERVAL_S": "fast"}, "POLL_INTERVAL_S"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "wait-stable", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
	}
}

// ---------- scroll-until

// 循环本身的判定（哪一轮停、上限、读屏重试、取消）由 scroll_test 的虚拟时钟用例覆盖；
// 这里只验 handler 这一层：参数、接上真实的读屏与滑动、outputs 与结论、默认节奏、动作超时。

var (
	pageOne   = listPage("条目 1", "条目 2", "条目 3")
	pageTwo   = listPage("条目 4", "条目 5")
	pageThree = listPage("条目 7", "目标")
	pageFour  = listPage("条目 9", "条目 10")
	halfDown  = "input swipe 960 810 960 270 300"
)

func TestScrollUntilScrollsUntilTargetAppears(t *testing.T) {
	out := adbtest.Run(t, "scroll-until", fakeDevice(t, screenSteps(pageOne, pageTwo, pageThree)...),
		map[string]any{"DIRECTION": "down", "TARGET_TEXT": "目标", "WAIT_AFTER_SWIPE_MS": "0"})
	wantCode(t, out, adb.CodeOK)
	// 目标翻两屏才出现：读 → 滑 → 读 → 滑 → 读到目标即停
	wantGestures(t, halfDown, halfDown)
	// 命中后把目标中心写进 outputs：下一步直接按坐标点
	wantOutputs(t, out, map[string]string{
		"swipes": "2", "matched_count": "1", "target_text": "目标", "target_id": "el_03", "target_x": "320", "target_y": "190",
	})
	wantStdout(t, out, "滑动 2 次")
}

// 不给 TARGET_TEXT 是找边缘：滑到画面不再变化为止，outputs 只有滑动次数。
func TestScrollUntilEdgeModeReportsSwipes(t *testing.T) {
	out := adbtest.Run(t, "scroll-until", fakeDevice(t, screenSteps(pageOne, pageTwo, pageTwo)...),
		map[string]any{"DIRECTION": "down", "WAIT_AFTER_SWIPE_MS": "0"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, halfDown, halfDown)
	wantOutputs(t, out, map[string]string{"swipes": "2"})
	wantStdout(t, out, "到边")
}

func TestScrollUntilTimesOutWithSwipesCount(t *testing.T) {
	out := adbtest.Run(t, "scroll-until", fakeDevice(t, screenSteps(pageOne, pageTwo, pageThree, pageFour)...),
		map[string]any{"DIRECTION": "down", "TARGET_TEXT": "没有的", "MAX_SWIPES": "3", "WAIT_AFTER_SWIPE_MS": "0"})
	wantCode(t, out, adb.CodeTimeout)
	// 滑满上限就收手
	wantGestures(t, halfDown, halfDown, halfDown)
	wantOutputs(t, out, map[string]string{"swipes": "3"})
	for _, want := range []string{"「没有的」", "已滑 3 次"} {
		if !strings.Contains(out.Result.Outputs["message"], want) {
			t.Errorf("message %q should mention %q", out.Result.Outputs["message"], want)
		}
	}
}

// 滑动被设备拒绝：原样报 ADB_ERROR，不再继续滚。
func TestScrollUntilReportsSwipeFailure(t *testing.T) {
	deviceEnv(t)
	out := adbtest.Run(t, "scroll-until",
		adbtest.Script(append([]string{
			`  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "Error: Injecting to another application requires INJECT_EVENTS" >&2; exit 1 ;;`,
		}, adbtest.DumpsXML(pageOne)...)...),
		map[string]any{"DIRECTION": "down", "TARGET_TEXT": "目标"})
	wantCode(t, out, adb.CodeADBError)
	// 报错之后不再继续滚
	wantGestures(t, halfDown)
}

// 默认滑完等 400ms 再读屏：两次滑动至少 800ms。
func TestScrollUntilWaitsAfterEachSwipeByDefault(t *testing.T) {
	out := adbtest.Run(t, "scroll-until", fakeDevice(t, screenSteps(pageOne, pageTwo)...),
		map[string]any{"DIRECTION": "down"})
	wantCode(t, out, adb.CodeOK)
	wantGestures(t, halfDown, halfDown)
	if out.Result.Duration < 800*time.Millisecond {
		t.Fatalf("returned after %v, before the two settle waits elapsed", out.Result.Duration)
	}
}

func TestScrollUntilHonoursActionTimeout(t *testing.T) {
	// 滑完的等待比动作超时长：以动作为准，仍是 TIMEOUT，原因注明动作超时先到期。
	// 动作超时要容得下一轮读屏加一次滑动（4 个 adb 进程），慢环境上才断在等待里。
	r := adbtest.Runner(t, "scroll-until", fakeDevice(t, screenSteps(pageOne)...))
	r.Timeout = 1500 * time.Millisecond
	out := adbtest.Capture(t, r, adbtest.WithSerial(map[string]any{"DIRECTION": "down", "WAIT_AFTER_SWIPE_MS": "5000"}))
	if out.Result.ExitCode != -1 || out.Result.Outputs["code"] != adb.CodeTimeout ||
		!strings.Contains(out.Result.Outputs["message"], "动作超时先到期") {
		t.Fatalf("got %s", out.Brief())
	}
	// 等待被动作超时打断之后不再继续滑
	wantGestures(t, halfDown)
}

func TestScrollUntilRejectsBadParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"缺 DIRECTION", map[string]any{}, "DIRECTION"},
		{"DIRECTION 不在四个方向内", map[string]any{"DIRECTION": "sideways"}, "DIRECTION"},
		{"MAX_SWIPES 小于 1", map[string]any{"DIRECTION": "down", "MAX_SWIPES": "0"}, "MAX_SWIPES"},
		{"DISTANCE_RATIO 不是数字", map[string]any{"DIRECTION": "down", "DISTANCE_RATIO": "half"}, "DISTANCE_RATIO"},
		{"DURATION_MS 非正", map[string]any{"DIRECTION": "down", "DURATION_MS": "0"}, "DURATION_MS"},
		{"WAIT_AFTER_SWIPE_MS 为负", map[string]any{"DIRECTION": "down", "WAIT_AFTER_SWIPE_MS": "-5"}, "WAIT_AFTER_SWIPE_MS"},
	}
	for _, c := range cases {
		out := adbtest.Run(t, "scroll-until", fakeDevice(t), c.params)
		wantCode(t, out, adb.CodeInvalidParam)
		if !strings.Contains(out.Result.Outputs["message"], c.want) {
			t.Errorf("%s: message %q should mention %s", c.name, out.Result.Outputs["message"], c.want)
		}
		wantGestures(t)
	}
}
