package foreground

import (
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adbcore"
)

// runOrFail 执行一次 adb ExecRequest，非零退出时返回带上下文的 error
// （handler 对段级失败只发 warning、继续其余段，故这里返回 error 而非 OpResult）。
func runOrFail(op *adb.OpContext, req adbcore.ExecRequest) (*adbcore.ExecResult, error) {
	res, err := adbcore.RunCommand(op.Ctx, req)
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, adbcore.NewOperationError("foreground-info", "adb command failed", strings.TrimSpace(res.Stderr), false)
	}
	return res, nil
}

// ActivityDump 采集 dumpsys activity activities 全文（前台 Activity 的解析输入）：
// foreground-info 与 wait-for-app 共用这同一来源。失败返回 *adb.Failure（设备离线
// DEVICE_OFFLINE / 其余 ADB_ERROR），ctx 结束原样返回。
func ActivityDump(op *adb.OpContext) (string, error) {
	res, err := adb.Run(op, "dumpsys activity activities", "shell", "dumpsys", "activity", "activities")
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}

// collectWindows 采集 dumpsys window displays 全文（焦点窗口解析输入）。
func collectWindows(op *adb.OpContext) (string, error) {
	res, err := runOrFail(op, op.Adb("shell", "dumpsys", "window", "displays"))
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}
