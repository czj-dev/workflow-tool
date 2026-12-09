package interact

import (
	"errors"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adbcore"
)

// 触手域的 adb I/O：每条设备端命令一个函数。失败一律经 adb.Run 归类成 *adb.Failure
// （设备离线 DEVICE_OFFLINE / 其余 ADB_ERROR），ctx 结束原样返回。

// tap 点一下 (x, y)；durationMS > 0 是长按——input 没有独立的长按命令，原地滑动等价。
func tap(op *adb.OpContext, x, y, durationMS int) error {
	if durationMS <= 0 {
		_, err := adb.Run(op, "点击", "shell", "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
		return err
	}
	return swipe(op, Swipe{X1: x, Y1: y, X2: x, Y2: y, DurationMS: durationMS})
}

// swipe 按 s 滑一次：input swipe x1 y1 x2 y2 时长。
func swipe(op *adb.OpContext, s Swipe) error {
	args := make([]string, 0, 9)
	for _, n := range []int{s.X1, s.Y1, s.X2, s.Y2, s.DurationMS} {
		args = append(args, strconv.Itoa(n))
	}
	_, err := adb.Run(op, "滑动", append([]string{"shell", "input", "swipe"}, args...)...)
	return err
}

// keyevent 按下 Android 键码 code。
func keyevent(op *adb.OpContext, code int) error {
	_, err := adb.Run(op, "按键", "shell", "input", "keyevent", strconv.Itoa(code))
	return err
}

// apkPath 用 `pm path` 问 pkg 的安装路径：已安装返回 APK 路径；未安装返回空串与 nil；
// 其余失败（设备离线 / adb 报错 / 起不来）返回 *adb.Failure，ctx 结束返回 ctx 错误。
//
// 未安装的报法各版本不一：多数是非零退出且没有输出，少数打印一句找不到；退出 0 却没有
// package: 行的也算未安装。这些说明的是「包不在这台设备上」而不是设备出了问题，所以由
// 调用方归 TARGET_NOT_FOUND。
func apkPath(op *adb.OpContext, pkg string) (string, error) {
	res, err := adb.Run(op, "查询安装路径", "shell", "pm", "path", pkg)
	if err != nil {
		var f *adb.Failure
		if errors.As(err, &f) && f.Code == adb.CodeADBError && res != nil && saysMissingPackage(res) {
			return "", nil
		}
		return "", err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if path := strings.TrimSpace(line); strings.HasPrefix(path, "package:") {
			return strings.TrimPrefix(path, "package:"), nil
		}
	}
	return "", nil
}

// saysMissingPackage 报告一次失败的 `pm path` 是否只是在说「包没装」。设备不在线的报错
// 已在上游归成 DEVICE_OFFLINE，走不到这里，所以 not found 不会被误读成设备问题。
func saysMissingPackage(res *adbcore.ExecResult) bool {
	detail := strings.ToLower(strings.TrimSpace(res.Stdout + " " + res.Stderr))
	return detail == "" || strings.Contains(detail, "unable to find package") || strings.Contains(detail, "not found")
}

// launch 经 monkey 发启动意图拉起 pkg：不用预知启动 Activity 的组件名。包没有
// LAUNCHER Activity（桌面上找不到图标）时 monkey 会明说 aborted，调用方据此报
// TARGET_NOT_FOUND。
func launch(op *adb.OpContext, pkg string) error {
	res, err := adb.Run(op, "拉起应用", "shell", "monkey", "-p", pkg, "-c", "android.intent.category.LAUNCHER", "1")
	if res != nil && strings.Contains(res.Stdout+res.Stderr, "monkey aborted") {
		return adb.NewFailure(adb.CodeTargetNotFound,
			"%s 没有可启动的入口（monkey aborted）：它可能没有 Launcher Activity，或已被停用", pkg)
	}
	return err
}
