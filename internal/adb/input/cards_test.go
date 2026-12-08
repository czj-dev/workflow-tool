package input

import (
	"os"
	"strings"
	"testing"

	"workflow-tool/internal/adb/adbtest"
)

// 输入卡接线：加载仓库里真实的 actions/adb-input-text.yaml，把卡片经 actionrun.Build（GUI
// 直跑与 workflow action step 共用的构造入口）跑在假设备上——卡片里的参数名要真能驱动
// handler（先例：interact 包的 cards_test）。这个域的 handler 不带结果码，只看退出码与
// 设备收到的命令。

// cardRun 模拟「表单预填默认值、用户补填其余参数后运行」：params 叠在卡片默认值之上。
func cardRun(t *testing.T, script string, params map[string]any) adbtest.Output {
	t.Helper()
	la := adbtest.LoadCard(t, "adb-input-text")
	os.Remove(os.Getenv("FAKE_ADB_LOG"))
	merged := adbtest.CardDefaults(la)
	for key, value := range params {
		merged[key] = value
	}
	return adbtest.RunCard(t, la, script, merged)
}

func TestInputTextCard(t *testing.T) {
	cases := []struct {
		name   string
		ime    string // 假设备当前的输入法
		params map[string]any
		want   []string // 设备应收到的命令
	}{
		// 纯 ASCII 直接 input text：默认不清空、不回车
		{"TEXT", otherIME, map[string]any{"TEXT": "hello"}, []string{"input text hello"}},
		// 含中文才走输入法；KEEP_IME=true 输完不切回原输入法
		{"KEEP_IME", otherIME, map[string]any{"TEXT": "你好", "KEEP_IME": "true"}, []string{
			"pm list packages com.android.adbkeyboard",
			"settings get secure default_input_method",
			"ime enable " + adbKeyboardIMEName,
			"ime set " + adbKeyboardIMEName,
			"am broadcast -a ADB_INPUT_B64 --es msg 5L2g5aW9",
		}},
		// 纯 ASCII 也先经 ADBKeyboard 清空焦点文本框，再输入
		{"CLEAR_FIRST", adbKeyboardIMEName, map[string]any{"TEXT": "hello", "CLEAR_FIRST": "true"}, []string{
			"pm list packages com.android.adbkeyboard",
			"settings get secure default_input_method",
			"ime enable " + adbKeyboardIMEName,
			"ime set " + adbKeyboardIMEName,
			"am broadcast -a ADB_CLEAR_TEXT",
			"am broadcast -a ADB_INPUT_B64 --es msg aGVsbG8=",
		}},
		// 输入成功之后回车提交
		{"SUBMIT", otherIME, map[string]any{"TEXT": "hello", "SUBMIT": "true"}, []string{"input text hello", "input keyevent 66"}},
	}

	la := adbtest.LoadCard(t, "adb-input-text")
	if la.Def.Command.Adb.Operation != "input-text" {
		t.Fatalf("adb-input-text 卡应走 input-text：实际 operation=%q", la.Def.Command.Adb.Operation)
	}
	declared := map[string]bool{}
	for _, spec := range la.Def.Params {
		declared[spec.ID] = true
	}
	for _, c := range cases {
		if !declared[c.name] {
			t.Errorf("adb-input-text 卡没有声明参数 %s", c.name)
			continue
		}
		delete(declared, c.name)
		out := cardRun(t, fakeKeyboard(t, c.ime, ""), c.params)
		if out.Result.ExitCode != 0 {
			t.Errorf("%s=%v: exit %d: %q", c.name, c.params[c.name], out.Result.ExitCode, out.Result.Stderr)
			continue
		}
		if got, want := deviceLog(t), strings.Join(c.want, "\n"); got != want {
			t.Errorf("%s=%v: device received:\n%s\nwant:\n%s", c.name, c.params[c.name], got, want)
		}
	}
	for id := range declared {
		t.Errorf("adb-input-text 卡的参数 %s 没有用例：取非默认值验证它能驱动 handler", id)
	}

	// 对照：不勾 KEEP_IME 时输完切回原输入法
	out := cardRun(t, fakeKeyboard(t, otherIME, ""), map[string]any{"TEXT": "你好"})
	if out.Result.ExitCode != 0 || !strings.HasSuffix(deviceLog(t), "ime set "+otherIME) {
		t.Errorf("默认应恢复原输入法：exit %d, device received:\n%s", out.Result.ExitCode, deviceLog(t))
	}
}
