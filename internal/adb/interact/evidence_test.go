package interact

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

// 失败留证：没找到 / 超时 / adb 报错时自动截一张现场图，路径进 outputs.screenshot_path、
// 原因后面附一句注明；截不成或截到纯色图（FLAG_SECURE / 熄屏）不盖住主结果码——路径留空、
// 注明原因，并尽力带出最后一帧的元素摘要。参数错误、命中歧义、设备离线说的是指令本身的
// 问题，不是屏幕上的事，不留证。

// screencapBranch 是假设备的截屏分支：先在设备日志里记一笔 shot（有没有截过看日志），
// 再按 shot 回放截屏结果。
func screencapBranch(shot string) string {
	return `  screencap) echo shot >> "$FAKE_ADB_LOG"; ` + shot + " ;;"
}

// pngBranch 回放一张有内容的截图（纯色图会被当成受保护页面拒收）。
func pngBranch(t *testing.T) string {
	t.Helper()
	return screencapBranch("printf '" + adbtest.Octal(adbtest.PNG(t, 4, 4)) + "'")
}

func TestTapTextTimeoutKeepsScreenshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "evidence.png")
	script := fakeDevice(t, append(adbtest.DumpsXML(loadingScreen), pngBranch(t))...)
	out := adbtest.Run(t, "tap-text", script, map[string]any{
		"TEXT": "设置", "TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.05", "OUTPUT_PATH": path})
	wantCode(t, out, adb.CodeTimeout)

	if out.Result.Outputs["screenshot_path"] != path {
		t.Fatalf("screenshot_path = %q, want %q", out.Result.Outputs["screenshot_path"], path)
	}
	data, err := os.ReadFile(path)
	if img, derr := png.Decode(bytes.NewReader(data)); err != nil || derr != nil || img.Bounds().Size().X != 4 {
		t.Fatalf("evidence file is not the screenshot: read err=%v decode err=%v", err, derr)
	}
	// stderr 只有一行：可读原因后面附一句留证附注，message 与它是同一行
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "超时") || !strings.Contains(out.Stderr[0], "现场截图："+path) {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	if out.Result.Outputs["message"] != out.Stderr[0] {
		t.Errorf("message %q should be the stderr line %q", out.Result.Outputs["message"], out.Stderr[0])
	}
	// 失败时尽力带出最后一帧的元素摘要
	if !strings.Contains(out.Result.Outputs["elements"], "加载中…") {
		t.Errorf("elements = %q, want the last frame's elements", out.Result.Outputs["elements"])
	}
	// 等待期间不碰屏幕，只在失败后截那一张
	if got := strings.Join(deviceLog(t), "\n"); got != "shot" {
		t.Errorf("device received %q, want only the evidence screenshot", got)
	}
}

// 受保护页面（FLAG_SECURE）截出来是整屏纯色：不留黑图，降级为元素摘要并注明原因。
func TestFailureOnProtectedScreenKeepsElementsInsteadOfBlackImage(t *testing.T) {
	black := adbtest.SolidPNG(t, 4, color.NRGBA{A: 255})
	dir := t.TempDir()
	script := fakeDevice(t, append(adbtest.DumpsXML(loadingScreen), screencapBranch("printf '"+adbtest.Octal(black)+"'"))...)
	out := adbtest.Run(t, "wait-for-text", script, map[string]any{
		"TEXT": "设置", "TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.05", "OUTPUT_DIR": dir})
	wantCode(t, out, adb.CodeTimeout)

	if out.Result.Outputs["screenshot_path"] != "" {
		t.Errorf("a solid image must not be kept, screenshot_path = %q", out.Result.Outputs["screenshot_path"])
	}
	for _, want := range []string{"超时", "现场截图未留存", "纯色"} {
		if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], want) {
			t.Errorf("stderr = %q, want one line mentioning %q", out.Stderr, want)
		}
	}
	if !strings.Contains(out.Result.Outputs["elements"], "加载中…") {
		t.Errorf("elements = %q, want the last frame's elements", out.Result.Outputs["elements"])
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("no file should be left behind, err=%v left=%v", err, left)
	}
}

// 截屏本身失败也不盖住主结果码：路径留空、原因注明，adb 的原始报错不另起一行。
func TestFailureWhenScreenshotFailsKeepsMainCode(t *testing.T) {
	shot := screencapBranch(`echo 'Failed to get displays' >&2; exit 1`)
	// 全程空树：永远算不上稳定，到点报 TIMEOUT
	out := adbtest.Run(t, "wait-stable", fakeDevice(t, append(screenSteps(emptyScreen), shot)...), map[string]any{
		"TIMEOUT_S": "1.5", "POLL_INTERVAL_S": "0.05", "OUTPUT_DIR": t.TempDir()})
	wantCode(t, out, adb.CodeTimeout)

	if out.Result.Outputs["screenshot_path"] != "" {
		t.Errorf("screenshot_path = %q, want empty", out.Result.Outputs["screenshot_path"])
	}
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "超时") ||
		!strings.Contains(out.Stderr[0], "现场截图未留存") || !strings.Contains(out.Stderr[0], "Failed to get displays") {
		t.Errorf("stderr = %q, want one line: reason + why no screenshot", out.Stderr)
	}
}

// 动作超时封顶先到期：那一刻的屏幕正是要看的，op 的 ctx 虽已到点，留证照截。
func TestActionTimeoutStillKeepsScreenshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "evidence.png")
	// 动作超时要容得下至少一轮读屏，最后一帧才留得下来
	r := adbtest.Runner(t, "tap-text", fakeDevice(t, append(adbtest.DumpsXML(loadingScreen), pngBranch(t))...))
	r.Timeout = 1500 * time.Millisecond
	out := adbtest.Capture(t, r, adbtest.WithSerial(map[string]any{
		"TEXT": "设置", "TIMEOUT_S": "30", "POLL_INTERVAL_S": "0.05", "OUTPUT_PATH": path}))

	if out.Result.ExitCode != -1 || out.Result.Outputs["code"] != adb.CodeTimeout || out.Result.Outputs["screenshot_path"] != path {
		t.Fatalf("got %s", out.Brief())
	}
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "动作超时先到期") ||
		!strings.Contains(out.Stderr[0], "现场截图："+path) {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	if !strings.Contains(out.Result.Outputs["elements"], "加载中…") {
		t.Errorf("elements = %q, want the last frame's elements", out.Result.Outputs["elements"])
	}
}

// 用户取消：沿用既有语义（退出码 -1 + ctx 错误，不带 code），也不再打扰设备截屏。
func TestCancelKeepsExistingSemanticsWithoutScreenshot(t *testing.T) {
	deviceEnv(t)
	r := adbtest.Runner(t, "tap", adbtest.Script(
		`  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; sleep 3 ;;`, pngBranch(t)))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		// 等设备真的收到命令再取消：取消一定落在命令执行途中
		log := os.Getenv("FAKE_ADB_LOG")
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if data, err := os.ReadFile(log); err == nil && strings.Contains(string(data), "tap 100 200") {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	out := adbtest.CaptureCtx(t, r, ctx, adbtest.WithSerial(map[string]any{"X": "100", "Y": "200"}))

	if out.Result.ExitCode != -1 || !errors.Is(out.Result.Err, context.Canceled) || out.Result.Duration > 2*time.Second {
		t.Fatalf("got %s after %v", out.Brief(), out.Result.Duration)
	}
	for _, key := range []string{"code", "screenshot_path"} {
		if _, has := out.Result.Outputs[key]; has {
			t.Errorf("取消不应带 %s: %v", key, out.Result.Outputs)
		}
	}
	if got := strings.Join(deviceLog(t), "\n"); got != "input tap 100 200" {
		t.Errorf("device received %q, want only the tap: a cancelled action must not screenshot", got)
	}
}

// 手势本身被系统拒绝（ADB_ERROR）同样留证：屏幕上可能正压着别的窗口。
func TestGestureFailureKeepsScreenshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "evidence.png")
	deviceEnv(t)
	r := adbtest.Runner(t, "tap", adbtest.Script(
		`  input) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "Error: Injecting to another application requires INJECT_EVENTS" >&2; exit 1 ;;`,
		pngBranch(t)))
	out := adbtest.Capture(t, r, adbtest.WithSerial(map[string]any{"X": "100", "Y": "200", "OUTPUT_PATH": path}))

	wantCode(t, out, adb.CodeADBError)
	if out.Result.Outputs["screenshot_path"] != path {
		t.Errorf("screenshot_path = %q, want %q", out.Result.Outputs["screenshot_path"], path)
	}
	if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "Injecting") || !strings.Contains(out.Stderr[0], "现场截图：") {
		t.Errorf("stderr = %q, want one line: reason + screenshot note", out.Stderr)
	}
}

// 拉起应用失败同样留证：留证按结果码走，触手类不分彼此（屏幕上可能正压着挡住启动的窗口）。
func TestLaunchFailureKeepsScreenshot(t *testing.T) {
	installed := `  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; echo "package:/data.app/com.example.app-1/base.apk" ;;`
	monkey := func(reply string) string {
		return `  monkey) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; ` + reply + " ;;"
	}
	cases := []struct {
		name, pm, monkey, code string
	}{
		{"拉起被系统拒绝", installed,
			monkey(`echo "Error: Activity not started, unable to resolve Intent" >&2; exit 1`), adb.CodeADBError},
		{"没有可启动的入口", installed,
			monkey(`echo "No activities found to run, monkey aborted." >&2; exit 252`), adb.CodeTargetNotFound},
		{"没装", `  pm) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; exit 1 ;;`, "", adb.CodeTargetNotFound},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "evidence.png")
		branches := []string{c.pm, pngBranch(t)}
		if c.monkey != "" {
			branches = append(branches, c.monkey)
		}
		out := adbtest.Run(t, "launch-app", fakeDevice(t, branches...),
			map[string]any{"PACKAGE": "com.example.app", "OUTPUT_PATH": path})

		wantCode(t, out, c.code)
		if out.Result.Outputs["screenshot_path"] != path {
			t.Errorf("%s: screenshot_path = %q, want %q", c.name, out.Result.Outputs["screenshot_path"], path)
		}
		if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], "现场截图："+path) {
			t.Errorf("%s: stderr = %q, want one line: reason + screenshot note", c.name, out.Stderr)
		}
	}
}

// 参数错误、命中歧义、设备离线不留证：截图补不了指令本身的毛病，设备离线时也截不到。
func TestFailuresAboutTheInstructionKeepNoScreenshot(t *testing.T) {
	cases := []struct {
		name, operation string
		script          []string
		params          map[string]any
		code            string
	}{
		{"参数错误", "tap-text", adbtest.DumpsXML(loadingScreen), map[string]any{}, adb.CodeInvalidParam},
		{"命中歧义", "tap-text", adbtest.DumpsXML(adbtest.DumpFixture), map[string]any{"TEXT": "设置"}, adb.CodeAmbiguousTarget},
		{"设备离线", "wait-for-text", []string{`  uiautomator) echo "error: device offline" >&2; exit 1 ;;`},
			map[string]any{"TEXT": "设置"}, adb.CodeDeviceOffline},
	}
	for _, c := range cases {
		out := adbtest.Run(t, c.operation, fakeDevice(t, append(c.script, pngBranch(t))...), c.params)
		wantCode(t, out, c.code)
		if _, has := out.Result.Outputs["screenshot_path"]; has {
			t.Errorf("%s: 不该留证，screenshot_path = %q", c.name, out.Result.Outputs["screenshot_path"])
		}
		if got := strings.Join(deviceLog(t), "\n"); got != "" {
			t.Errorf("%s: device received %q, no screenshot expected", c.name, got)
		}
		if len(out.Stderr) != 1 {
			t.Errorf("%s: stderr = %q, want exactly one line", c.name, out.Stderr)
		}
	}
}
