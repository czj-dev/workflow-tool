package interact

import (
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
)

// namedKeys 是 KEYCODE 参数认的具名键 → Android KeyEvent.KEYCODE_* 键码（数值取自 SDK 的
// android.view.KeyEvent 常量）。只收录手机 / 车机会用到的键，其余按键直接填键码数字。
// 在本地查表而不是把名字交给设备，是为了未知键名在碰设备之前就报 INVALID_PARAM，
// 且不依赖各 ROM 对 keyevent 名字的支持程度。
var namedKeys = map[string]int{
	// 导航
	"dpad_up": 19, "dpad_down": 20, "dpad_left": 21, "dpad_right": 22, "dpad_center": 23,
	"back": 4, "home": 3, "menu": 82, "app_switch": 187, "assist": 219, "search": 84,
	"notification": 83,
	// 编辑
	"tab": 61, "space": 62, "enter": 66, "del": 67, "forward_del": 112, "escape": 111,
	"move_home": 122, "move_end": 123, "page_up": 92, "page_down": 93, "insert": 124,
	"clear": 28, "cut": 277, "copy": 278, "paste": 279,
	// 修饰键
	"shift_left": 59, "shift_right": 60, "alt_left": 57, "alt_right": 58,
	"ctrl_left": 113, "ctrl_right": 114, "sym": 63, "caps_lock": 115,
	// 音量与媒体
	"volume_up": 24, "volume_down": 25, "volume_mute": 164, "mute": 91,
	"media_play": 126, "media_pause": 127, "media_play_pause": 85, "media_stop": 86,
	"media_next": 87, "media_previous": 88, "media_rewind": 89, "media_fast_forward": 90,
	"media_record": 130,
	// 系统
	"power": 26, "sleep": 223, "wakeup": 224, "camera": 27, "call": 5, "endcall": 6,
	"brightness_up": 221, "brightness_down": 220, "settings": 176,
	"language_switch": 204, "voice_assist": 231,
	// 字母与符号（数字键的键码是 7–16，直接填数字即可）
	"a": 29, "b": 30, "c": 31, "d": 32, "e": 33, "f": 34, "g": 35, "h": 36, "i": 37, "j": 38,
	"k": 39, "l": 40, "m": 41, "n": 42, "o": 43, "p": 44, "q": 45, "r": 46, "s": 47, "t": 48,
	"u": 49, "v": 50, "w": 51, "x": 52, "y": 53, "z": 54,
	"star": 17, "pound": 18, "comma": 55, "period": 56, "minus": 69, "equals": 70, "plus": 81,
}

// KeyCode 把 KEYCODE 参数解析成 Android 键码：纯数字一律按键码解释（"3" 是 HOME 的键码 3，
// 不是数字键 3）；其余按具名键查表（不区分大小写，可带 KEYCODE_ 前缀）。
// 空值、负数、未知键名 → *adb.Failure{INVALID_PARAM}。
func KeyCode(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, adb.NewFailure(adb.CodeInvalidParam, "KEYCODE 必填：具名键（back / home / enter …）或 Android 键码数字")
	}
	if code, err := strconv.Atoi(raw); err == nil {
		if code < 0 {
			return 0, adb.NewFailure(adb.CodeInvalidParam, "KEYCODE 必须是不小于 0 的键码数字，实际为 %q", raw)
		}
		return code, nil
	}
	name := strings.TrimPrefix(strings.ToLower(raw), "keycode_")
	if code, ok := namedKeys[name]; ok {
		return code, nil
	}
	return 0, adb.NewFailure(adb.CodeInvalidParam,
		"未知的 KEYCODE %q：填具名键（back / home / enter / tab / del …）或 Android 键码数字", raw)
}
