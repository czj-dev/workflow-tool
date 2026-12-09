package interact

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// KEYCODE 既认具名键（不区分大小写、可带 KEYCODE_ 前缀），也认 Android 键码数字。
// 纯数字一律按键码解释（"3" 是 HOME 的键码 3，不是数字键 3）：旧卡一直让用户填数字。
func TestKeyCode(t *testing.T) {
	cases := map[string]int{
		// 导航与系统键
		"back": 4, "home": 3, "menu": 82, "dpad_up": 19, "dpad_center": 23,
		"volume_up": 24, "volume_down": 25, "power": 26, "app_switch": 187, "voice_assist": 231,
		// 编辑键
		"enter": 66, "tab": 61, "del": 67, "escape": 111, "move_end": 123, "space": 62,
		// 媒体键
		"media_play": 126, "media_play_pause": 85, "media_next": 87,
		// 字符键
		"a": 29, "z": 54,
		// 大小写、前缀、首尾空白
		"HOME": 3, "keycode_home": 3, "KEYCODE_BACK": 4, " Back ": 4,
		// 数字键码原样透传（含与数字键同名的 0–9）
		"3": 3, "82": 82, "187": 187, " 66 ": 66, "0": 0, "9": 9,
	}
	for raw, want := range cases {
		got, err := KeyCode(raw)
		if err != nil || got != want {
			t.Errorf("KeyCode(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}

	for _, raw := range []string{"", "homey", "volume", "-1", "3.5", "back home", "0x1b"} {
		if _, err := KeyCode(raw); err == nil {
			t.Errorf("KeyCode(%q) should be rejected", raw)
		} else {
			assertInvalid(t, err)
		}
	}
}

// 具名键表覆盖动作卡预设用到的每一个键（卡片测试会逐个预设真跑一遍）。
func TestNamedKeysCoverCardPresets(t *testing.T) {
	for _, name := range []string{
		"home", "back", "menu", "power", "volume_up", "volume_down", "voice_assist",
		"media_play", "media_play_pause", "dpad_up", "dpad_down", "dpad_left", "dpad_right",
		"dpad_center", "enter", "del", "tab", "app_switch", "search", "notification",
		"volume_mute", "media_previous", "media_next", "brightness_up", "brightness_down",
		"settings", "wakeup", "sleep",
	} {
		if _, ok := namedKeys[name]; !ok {
			t.Errorf("具名键表缺少 %q", name)
		}
	}
}

// 动作指南的「触手」一节有一张具名键全表：新增具名键而忘了更新文档，用户就只能翻源码。
// 表与实现互相核对——表里每个键的键码要是对的，实现里的每个键都要在表里。
func TestNamedKeysMatchActionGuide(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "action.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "**具名键**")
	end := strings.Index(text, "触手类的行为契约")
	if start < 0 || end < start {
		t.Fatal("docs/action.md 里找不到具名键表（**具名键** … 触手类的行为契约）")
	}

	// 表里的一项形如「`back`（4）」：按反引号切开，取「紧跟全角左括号」的那一段。
	documented := map[string]string{}
	parts := strings.Split(text[start:end], "`")
	for i := 1; i+1 < len(parts); i += 2 {
		rest, ok := strings.CutPrefix(parts[i+1], "（")
		if !ok {
			continue
		}
		if close := strings.Index(rest, "）"); close > 0 {
			documented[parts[i]] = rest[:close]
		}
	}
	for name, code := range namedKeys {
		if documented[name] != strconv.Itoa(code) {
			t.Errorf("具名键 %s（%d）与 docs/action.md 的具名键表不一致：文档里是 %q", name, code, documented[name])
		}
	}
	for name := range documented {
		if _, ok := namedKeys[name]; !ok {
			t.Errorf("docs/action.md 的具名键表里有实现不认识的键 %s", name)
		}
	}
}
