package uidump

import (
	"strings"

	"workflow-tool/internal/adb"
)

// Path 是 uiautomator dump 的设备端中转文件。走文件中转而非 exec-out /dev/tty：
// 后者在部分 ROM 上不落盘、行为不稳（实测文件中转可靠）。
const Path = "/sdcard/window_dump.xml"

// Dump 执行一次 uiautomator dump 并读回 XML 全文。
//
// 每次采集先清掉旧文件：dump 失败（如无障碍服务占用、画面一直在动拿不到 idle）时
// exit code 可能为 0，不清的话会把上一次的残留快照当成当前画面——轮询类操作
// （等待 / 滚动查找）会据此误判。因此 dump 之后仍校验产物含 <hierarchy 才算成功。
//
// 失败返回 *adb.Failure（dump 失败归 ADB_ERROR，设备离线归 DEVICE_OFFLINE）或
// ctx 错误（用户取消 / 超时），由调用方经 OpContext.Result 收口。
func Dump(op *adb.OpContext) (string, error) {
	if _, err := adb.Run(op, "清理旧的 dump 文件", "shell", "rm", "-f", Path); err != nil {
		return "", err
	}

	res, err := adb.Run(op, "uiautomator dump", "shell", "uiautomator", "dump", Path)
	if err != nil {
		return "", err
	}
	// 失败信息可能走 stdout 且 exit code 为 0（如 "ERROR: could not get idle state."）。
	if out := strings.TrimSpace(res.Stdout + res.Stderr); strings.Contains(out, "ERROR") {
		return "", adb.NewFailure(adb.CodeADBError, "uiautomator dump 失败: %s", out)
	}

	res, err = adb.Run(op, "读取 dump 文件", "shell", "cat", Path)
	if err != nil {
		return "", err
	}
	if !strings.Contains(res.Stdout, "<hierarchy") {
		return "", adb.NewFailure(adb.CodeADBError, "uiautomator dump 未产出 hierarchy XML: %s", res.Stdout)
	}
	return res.Stdout, nil
}
