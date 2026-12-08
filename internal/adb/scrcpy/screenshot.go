package scrcpy

import (
	"os"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screencap"
	"workflow-tool/internal/adbcore"
)

// handleScreenshot captures a PNG via `adb exec-out screencap -p` and writes the
// raw bytes to OUTPUT_PATH. Ported from ADBKit recording.go TakeScreenshot.
//
// 采集与 PNG 前缀噪声剥离由 screencap 包提供（读屏/触手的失败留证共用同一份）。
// The resolved path is emitted via EmitStdout (the upstream save dialog is out
// of scope in this framework).
func handleScreenshot(op *adb.OpContext) adb.OpResult {
	outputPath := op.ParamStr("OUTPUT_PATH")
	if outputPath == "" {
		return adb.OpResult{ExitCode: 2, Err: adbcore.NewOperationError("screenshot", "OUTPUT_PATH is required", "", false)}
	}

	// DISPLAY_ID 可选：多 display 设备用 -d 指定截哪块屏，避免默认屏不确定 + 警告噪声。
	png, noise, fail := screencap.Capture(op, op.ParamStr("DISPLAY_ID"))
	if fail != nil {
		return *fail
	}
	if noise != "" {
		op.EmitStderr(noise) // 把被剥掉的警告透传给前端，便于排查
	}

	if err := os.WriteFile(outputPath, []byte(png), 0o644); err != nil {
		return adb.OpResult{ExitCode: -1, Err: adbcore.NewOperationError("screenshot", "Failed to write screenshot file", err.Error(), true), Stderr: err.Error()}
	}

	op.EmitStdout(outputPath)
	return adb.OpResult{ExitCode: 0, Stdout: outputPath}
}
