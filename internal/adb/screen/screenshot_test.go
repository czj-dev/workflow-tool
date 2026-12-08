package screen

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

// screenScript 是能读屏也能截屏的假 adb：screencap 分支的行为由 shot 给出。
func screenScript(shot string) string {
	return adbtest.Script(append(adbtest.DumpsXML(adbtest.DumpFixture), "  screencap) "+shot+" ;;")...)
}

func screenshotScript(pngData []byte) string {
	return screenScript("printf '" + adbtest.Octal(pngData) + "'")
}

// read-screen 带 SCREENSHOT=true 时顺带截屏落盘，路径写进 screenshot_path。
func TestReadScreenScreenshotToOutputPath(t *testing.T) {
	image := adbtest.PNG(t, 4, 4)
	path := filepath.Join(t.TempDir(), "frame.png")
	out := runADB(t, "read-screen", screenshotScript(image), map[string]any{"SCREENSHOT": true, "OUTPUT_PATH": path})
	if out.Result.ExitCode != 0 || out.Result.Outputs["code"] != "OK" || out.Result.Outputs["screenshot_path"] != path {
		t.Fatalf("got %s", out.Brief())
	}
	written, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(written, image) {
		t.Fatalf("screenshot file: err=%v equal=%v", err, bytes.Equal(written, image))
	}

	// 不要求截图时不截：没有 screenshot_path
	if _, has := readScreen(t, nil).Result.Outputs["screenshot_path"]; has {
		t.Errorf("screenshot_path should be absent unless SCREENSHOT=true")
	}
}

// 没给 OUTPUT_PATH 时的落盘位置：OUTPUT_DIR 之下按时间戳命名（目录不存在则创建），
// 连 OUTPUT_DIR 也没有就落系统临时目录。
func TestReadScreenScreenshotDefaultLocations(t *testing.T) {
	image := adbtest.PNG(t, 2, 2)

	dir := filepath.Join(t.TempDir(), "evidence", "run-1")
	out := runADB(t, "read-screen", screenshotScript(image), map[string]any{"SCREENSHOT": true, "OUTPUT_DIR": dir})
	path := out.Result.Outputs["screenshot_path"]
	if out.Result.ExitCode != 0 || filepath.Dir(path) != dir ||
		!strings.HasPrefix(filepath.Base(path), "screenshot-") || !strings.HasSuffix(path, ".png") {
		t.Fatalf("got %s", out.Brief())
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, image) {
		t.Fatalf("OUTPUT_DIR screenshot: err=%v", err)
	}

	out = runADB(t, "read-screen", screenshotScript(image), map[string]any{"SCREENSHOT": true})
	path = out.Result.Outputs["screenshot_path"]
	// os.TempDir() 在 macOS 上带尾斜杠，经 filepath.Join 归一后再比
	if out.Result.ExitCode != 0 || !strings.HasPrefix(path, filepath.Join(os.TempDir(), "screenshot-")) || !strings.HasSuffix(path, ".png") {
		t.Fatalf("got %s", out.Brief())
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("temp screenshot should exist: %v", err)
	}
}

// 显式要的截图没拿到就是失败（SCREENSHOT_FAILED），不留文件、原因一行说清；屏幕已经
// 读到了，元素摘要仍随 outputs 带出。
func TestReadScreenScreenshotFailures(t *testing.T) {
	cases := []struct {
		name, script, reason string
	}{
		{"screencap 失败", screenScript(`echo 'Failed to get displays' >&2; exit 1`), "Failed to get displays"},
		{"输出不是 PNG", screenScript(`echo 'not a png'`), "PNG"},
		{"目录不存在", screenshotScript(adbtest.PNG(t, 4, 4)), "missing"},
	}
	for _, c := range cases {
		// OUTPUT_PATH 是显式文件路径：所在目录不存在算失败，不擅自创建
		path := filepath.Join(t.TempDir(), "missing", "frame.png")
		if c.name != "目录不存在" {
			path = filepath.Join(t.TempDir(), "frame.png")
		}
		out := runADB(t, "read-screen", c.script, map[string]any{"SCREENSHOT": true, "OUTPUT_PATH": path})
		if out.Result.ExitCode != 1 || out.Result.Outputs["code"] != adb.CodeScreenshotFailed {
			t.Errorf("%s: got %s", c.name, out.Brief())
		}
		if _, has := out.Result.Outputs["screenshot_path"]; has {
			t.Errorf("%s: 没留成截图就不该有 screenshot_path: %s", c.name, out.Brief())
		}
		// 屏幕已经读到了：元素摘要照常带出，不随截图一起丢掉
		if !strings.Contains(out.Result.Outputs["elements"], "设置") || out.Result.Outputs["width"] != "1920" {
			t.Errorf("%s: 截图失败也应带出已读到的元素摘要，outputs = %v", c.name, out.Result.Outputs)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: no file should be left behind, stat err = %v", c.name, err)
		}
		// 失败时 stderr 只有一行可读原因
		if len(out.Stderr) != 1 || !strings.Contains(out.Stderr[0], c.reason) {
			t.Errorf("%s: stderr = %v", c.name, out.Stderr)
		}
	}
}

// 受保护页面（FLAG_SECURE）/ 熄屏截到的是整屏纯色：屏幕读到了，只是这一帧截不下来——读屏
// 照常成功，降级为仅节点摘要并注明原因（没有 screenshot_path、不留文件）。
func TestReadScreenDegradesWhenScreenshotIsSolid(t *testing.T) {
	black := adbtest.SolidPNG(t, 4, color.NRGBA{A: 255})
	path := filepath.Join(t.TempDir(), "frame.png")
	out := runADB(t, "read-screen", screenshotScript(black), map[string]any{"SCREENSHOT": true, "OUTPUT_PATH": path})
	res := out.Result
	if res.ExitCode != 0 || res.Err != nil || res.Outputs["code"] != adb.CodeOK || res.Outputs["success"] != "true" {
		t.Fatalf("got %s", out.Brief())
	}
	if _, has := res.Outputs["screenshot_path"]; has {
		t.Errorf("纯色图不留，不该有 screenshot_path: %s", out.Brief())
	}
	if !strings.Contains(res.Outputs["elements"], "设置") || res.Outputs["element_count"] != "9" || out.Trees != 1 {
		t.Errorf("降级后元素摘要照常给出: %s trees=%d", out.Brief(), out.Trees)
	}
	// 原因注明在 message 里，stderr 另有一行提示（成功收尾，不算失败）
	for _, line := range append([]string{res.Outputs["message"]}, out.Stderr...) {
		if !strings.Contains(line, "截图") || !strings.Contains(line, "纯色") {
			t.Errorf("原因应注明截图是纯色图: %q", line)
		}
	}
	if len(out.Stderr) != 1 {
		t.Errorf("stderr = %q, want exactly one note line", out.Stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("纯色文件不应留存, stat err = %v", err)
	}
}
