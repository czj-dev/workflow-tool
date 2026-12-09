package input

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
)

func TestPlanInput(t *testing.T) {
	cases := []struct {
		name string
		text string
		clip bool
	}{
		{"pure ascii", "hello", false},
		{"ascii with spaces", "hello world 123", false},
		{"digits and punctuation", "a=b-1_2.3", false},
		{"chinese", "你好", true},
		{"mixed", "abc你好", true},
		{"emoji", "ok👍", true},
		{"newline", "a\nb", true},
		{"carriage return", "a\rb", true},
		{"tab", "a\tb", true},
	}
	for _, c := range cases {
		if got := planInput(c.text); got.UseKeyboard != c.clip {
			t.Errorf("%s: planInput(%q).UseKeyboard = %v, want %v", c.name, c.text, got.UseKeyboard, c.clip)
		}
	}
}

func TestEscapeForInputText(t *testing.T) {
	if got, want := escapeForInputText("hello world"), "hello%sworld"; got != want {
		t.Errorf("escapeForInputText = %q, want %q", got, want)
	}
	if got, want := escapeForInputText("a  b"), "a%s%sb"; got != want {
		t.Errorf("escapeForInputText = %q, want %q", got, want)
	}
	if got, want := escapeForInputText("nospace"), "nospace"; got != want {
		t.Errorf("escapeForInputText = %q, want %q", got, want)
	}
}

func TestHandleInputTextRequiresText(t *testing.T) {
	op := &adb.OpContext{Ctx: context.Background(), Params: map[string]any{}}
	res := handleInputText(op)
	if res.ExitCode != 2 {
		t.Errorf("ExitCode = %d, want 2", res.ExitCode)
	}
	if res.Err == nil {
		t.Error("expected non-nil Err for empty TEXT")
	}
}

// ---------- CLEAR_FIRST / SUBMIT（经真实 ADBRunner + 假设备）

// fakeKeyboard 是一台装了 ADBKeyboard 的假设备：收到的设备端命令逐条记进 FAKE_ADB_LOG，当前
// 输入法是 curIME。imeTail 接在 ime 分支末尾，用来模拟输入法不可用（非零退出）。
func fakeKeyboard(t *testing.T, curIME, imeTail string) string {
	t.Helper()
	t.Setenv("FAKE_ADB_LOG", filepath.Join(t.TempDir(), "adb.log"))
	record := func(pattern, tail string) string {
		return fmt.Sprintf(`  %s) shift 3; echo "$*" >> "$FAKE_ADB_LOG"; %s ;;`, pattern, tail)
	}
	return adbtest.Script(
		record("input*", ""),
		record("ime", imeTail),
		record("am", ""),
		record("pm", `echo "package:com.android.adbkeyboard"`),
		record("settings", "echo "+curIME),
	)
}

// deviceLog 读回假设备收到的设备端命令，一条一行（没收到命令是空串）。
func deviceLog(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv("FAKE_ADB_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(data), "\n")
}

// wantCommands 断言假设备收到的设备端命令恰好是 want（一条不多一条不少）。
func wantCommands(t *testing.T, want ...string) {
	t.Helper()
	if got, joined := deviceLog(t), strings.Join(want, "\n"); got != joined {
		t.Fatalf("device received:\n%s\nwant:\n%s", got, joined)
	}
}

const (
	adbKeyboardIMEName = "com.android.adbkeyboard/.AdbIME"
	otherIME           = "com.other.inputmethod/.SoftKeyboard"
)

func TestPlainASCIIGoesStraightToInputText(t *testing.T) {
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, otherIME, ""), adbtest.WithSerial(map[string]any{"TEXT": "hello"}))
	if out.Result.ExitCode != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	wantCommands(t, "input text hello")
}

// CLEAR_FIRST：先经 ADBKeyboard 清空焦点文本，再输入——纯 ASCII 文本也因此走输入法。
func TestClearFirstRoutesThroughKeyboardAndClearsFirst(t *testing.T) {
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, adbKeyboardIMEName, ""),
		adbtest.WithSerial(map[string]any{"TEXT": "hello", "CLEAR_FIRST": "true"}))
	if out.Result.ExitCode != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	wantCommands(t,
		"pm list packages com.android.adbkeyboard",
		"settings get secure default_input_method",
		"ime enable "+adbKeyboardIMEName,
		"ime set "+adbKeyboardIMEName,
		"am broadcast -a ADB_CLEAR_TEXT",
		"am broadcast -a ADB_INPUT_B64 --es msg aGVsbG8=",
	)
}

// 输入法不可用、而文本本身 input text 能输：清空改用「MOVE_END + 50×DEL」兜底，输入照常完成。
func TestClearFirstFallsBackToKeyEventsWhenKeyboardUnavailable(t *testing.T) {
	broken := `echo "Error: enable failed" >&2; exit 1`
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, adbKeyboardIMEName, broken),
		adbtest.WithSerial(map[string]any{"TEXT": "hello", "CLEAR_FIRST": "true"}))
	if out.Result.ExitCode != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	wantCommands(t,
		"pm list packages com.android.adbkeyboard",
		"settings get secure default_input_method",
		"ime enable "+adbKeyboardIMEName,
		clearKeysScript,
		"input text hello",
	)
	// 输入法用不了这件事照实说：adb 的报错之后一行说明改走了按键
	if len(out.Stderr) != 2 || !strings.Contains(out.Stderr[1], "ADBKeyboard 不可用") {
		t.Errorf("stderr = %q, want adb's error then one line saying the keyboard is unavailable", out.Stderr)
	}
}

// 非 ASCII 文本只有输入法能输：输入法不可用就是失败，不会退回去用 input text 乱输一气。
func TestClearFirstWithNonASCIITextFailsWhenKeyboardUnavailable(t *testing.T) {
	broken := `echo "Error: enable failed" >&2; exit 1`
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, adbKeyboardIMEName, broken),
		adbtest.WithSerial(map[string]any{"TEXT": "你好", "CLEAR_FIRST": "true"}))
	if out.Result.ExitCode == 0 {
		t.Fatalf("must fail, got %s", out.Brief())
	}
	if log := deviceLog(t); strings.Contains(log, "input ") {
		t.Errorf("input text cannot type non-ASCII, device received %q", log)
	}
}

// SUBMIT：输入之后回车提交。
func TestSubmitPressesEnterAfterInput(t *testing.T) {
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, otherIME, ""),
		adbtest.WithSerial(map[string]any{"TEXT": "hello", "SUBMIT": "true"}))
	if out.Result.ExitCode != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	wantCommands(t, "input text hello", "input keyevent 66")
}

// 走输入法的输入：回车排在恢复原输入法之后，按用户平时的输入法提交。
func TestSubmitPressesEnterAfterRestoringKeyboard(t *testing.T) {
	out := adbtest.Run(t, "input-text", fakeKeyboard(t, otherIME, ""),
		adbtest.WithSerial(map[string]any{"TEXT": "你好", "SUBMIT": "true"}))
	if out.Result.ExitCode != 0 {
		t.Fatalf("got %s", out.Brief())
	}
	wantCommands(t,
		"pm list packages com.android.adbkeyboard",
		"settings get secure default_input_method",
		"ime enable "+adbKeyboardIMEName,
		"ime set "+adbKeyboardIMEName,
		"am broadcast -a ADB_INPUT_B64 --es msg 5L2g5aW9",
		"ime set "+otherIME,
		"input keyevent 66",
	)
}

// 兜底清空 = 光标移到末尾，再退格 50 次；各版本 Android 都认的最朴素写法，一次 adb 会话发完。
func TestClearKeysScriptMovesToEndThenDeletesFiftyTimes(t *testing.T) {
	if !strings.HasPrefix(clearKeysScript, "input keyevent 123; input keyevent 67") {
		t.Errorf("clearKeysScript = %q, want MOVE_END then DEL", clearKeysScript)
	}
	if got := strings.Count(clearKeysScript, "input keyevent 67"); got != 50 {
		t.Errorf("clearKeysScript deletes %d times, want 50", got)
	}
	if strings.Contains(clearKeysScript, "\n") || strings.HasSuffix(clearKeysScript, ";") {
		t.Errorf("clearKeysScript = %q, want one line with no trailing separator", clearKeysScript)
	}
}
