// Package input 是 adb 输入域：input-text operation 按 ASCII / 非 ASCII 路由，
// 含中文等非 ASCII 文本经 ADBKeyboard 输入法广播输入（input text 命令不支持非 ASCII）。
package input

import (
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adbcore"
)

// inputPlan 是 planInput 的路由结果。
type inputPlan struct {
	UseKeyboard bool
}

// planInput 决定输入路径：含非 ASCII（中文/emoji）或控制字符（换行/制表）走
// ADBKeyboard 输入法广播，其余走原生 input text（与历史行为一致）。
func planInput(text string) inputPlan {
	for _, r := range text {
		if r > 127 || r == '\n' || r == '\r' || r == '\t' {
			return inputPlan{UseKeyboard: true}
		}
	}
	return inputPlan{}
}

// escapeForInputText 把空格转为 %s（input text 无法直接输入字面空格）。
func escapeForInputText(s string) string {
	return strings.ReplaceAll(s, " ", "%s")
}

// clearKeysScript 是输入法不可用时的清空兜底：光标移到文本末尾（KEYCODE_MOVE_END = 123），
// 再退格 50 次（KEYCODE_DEL = 67）。一条命令只发一个键是各版本 Android 都认的写法；整段放进
// 同一个 shell 会话顺序执行，免去 51 次 adb 往返。
var clearKeysScript = "input keyevent 123; " + strings.TrimSuffix(strings.Repeat("input keyevent 67; ", 50), "; ")

func init() {
	adb.RegisterOperation("input-text", handleInputText)
}

// handleInputText 按 planInput 路由：纯 ASCII 走原生 input text（空格转 %s），含非 ASCII 或要
// 先清空（CLEAR_FIRST）走 ADBKeyboard 输入法广播；SUBMIT 在输入成功之后回车提交。
func handleInputText(op *adb.OpContext) adb.OpResult {
	text := op.ParamStr("TEXT")
	if text == "" {
		return adb.OpResult{ExitCode: 2, Err: adbcore.NewOperationError("input-text", "TEXT is required", "", false)}
	}
	clearFirst := op.ParamBool("CLEAR_FIRST")
	res := adb.OpResult{}
	if clearFirst || planInput(text).UseKeyboard {
		var unavailable bool
		if res, unavailable = runViaKeyboard(op, text, clearFirst); unavailable && clearFirst && !planInput(text).UseKeyboard {
			// 输入法用不了，但这段文本 input text 输得了：清空改走按键兜底，输入照常完成
			op.EmitStderr("ADBKeyboard 不可用，改用「MOVE_END + 50×DEL」清空后 input text")
			res = runDirect(op, text, true)
		}
	} else {
		res = runDirect(op, text, false)
	}
	return submitIfNeeded(op, res)
}

// runDirect 原生路径：CLEAR_FIRST 时先按键清空焦点文本，再 adb shell input text <escaped>。
func runDirect(op *adb.OpContext, text string, clearFirst bool) adb.OpResult {
	op.EmitStdout("路径: input text（ASCII）")
	if clearFirst {
		if _, fail := runOrFail(op, "input-text", "清空焦点文本失败", op.Adb("shell", clearKeysScript), false); fail != nil {
			return *fail
		}
		op.EmitStdout("已清空焦点文本（MOVE_END + 50×DEL）")
	}
	if _, fail := runOrFail(op, "input-text", "input text 执行失败", op.Adb("shell", "input", "text", escapeForInputText(text)), false); fail != nil {
		return *fail
	}
	op.EmitStdout("已输入")
	return adb.OpResult{ExitCode: 0, Stdout: "已输入"}
}

// submitIfNeeded 在输入成功且 SUBMIT=true 时回车提交（KEYCODE_ENTER = 66）；其余原样交回。
// 回车排在输入法恢复之后：按用户平时用的输入法提交。
func submitIfNeeded(op *adb.OpContext, res adb.OpResult) adb.OpResult {
	if res.ExitCode != 0 || !op.ParamBool("SUBMIT") {
		return res
	}
	if _, fail := runOrFail(op, "input-text", "回车提交失败", op.Adb("shell", "input", "keyevent", "66"), false); fail != nil {
		return *fail
	}
	op.EmitStdout("已回车提交")
	res.Stdout += "\n已回车提交"
	return res
}

// runOrFail 执行一次 adb ExecRequest（与 package 域同款约定）：
// 非零退出时推送 stderr 并构造结构化 OperationError。
func runOrFail(op *adb.OpContext, opName, failMsg string, req adbcore.ExecRequest, retryable bool) (*adbcore.ExecResult, *adb.OpResult) {
	res, err := adbcore.RunCommand(op.Ctx, req)
	if res == nil {
		return nil, &adb.OpResult{ExitCode: -1, Err: err, Stderr: err.Error()}
	}
	if res.ExitCode != 0 {
		op.EmitStderr(res.Stderr)
		return nil, &adb.OpResult{
			ExitCode: res.ExitCode,
			Stderr:   res.Stderr,
			Err:      adbcore.NewOperationError(opName, failMsg, strings.TrimSpace(res.Stderr), retryable),
		}
	}
	return res, nil
}
