// Package interact 是 adb 触手域：点击、滑动、按键、拉起应用，以及「等文本出现 / 等应用到
// 前台 / 等界面稳定 / 滚动查找」这些高频小循环。循环的判定是无设备依赖的纯函数（poll /
// locate / awaitStable / awaitApp / scrollUntil），设备 I/O 见 collect.go，handler 接线见
// register.go，失败收口与留证见 evidence.go。
package interact

import (
	"context"
	"errors"
	"strings"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
	"workflow-tool/internal/adb/screencap"
)

// 失败留证：没找到 / 超时 / adb 报错说的是「屏幕上没等到」，那一刻的屏幕正是要看的——
// 自动截一张现场图，路径进 outputs.screenshot_path，原因后面附一句注明。参数错误、命中
// 歧义、设备离线说的是指令本身的问题，截图补不了，不留证。
//
// 留证是尽力而为，绝不盖住主结果码：截不成、截到纯色图（FLAG_SECURE / 熄屏）、操作已被
// 取消 → screenshot_path 留空、原因里注明；元素摘要仍尽力带出最后一帧的。

// evidenceBudget 是留证截图自己的时限（ctx 与这条 adb 命令共用）：收尾不该再被一条卡住的
// screencap 拖住，也不该继承已经到点的动作超时。
const evidenceBudget = 10 * time.Second

// keepsScreenshot 报告某结果码的失败要不要留现场截图。
func keepsScreenshot(code string) bool {
	switch code {
	case adb.CodeTargetNotFound, adb.CodeTimeout, adb.CodeADBError:
		return true
	}
	return false
}

// finish 是触手 handler 的统一失败出口：adb 归类过的失败（*adb.Failure）按其结果码收口
// 并留证；其余（ctx 结束）沿用 OpContext.Result 的中断语义，只有动作超时封顶先到期
// （归成 TIMEOUT）才同样留证。last 是最后读到的一帧（没读过屏传零值）。
func finish(op *adb.OpContext, err error, last screen.Snapshot) adb.OpResult {
	var f *adb.Failure
	if errors.As(err, &f) {
		return failure(op, f.Code, f.Message, nil, last)
	}
	return aborted(op, err, last)
}

// failure 是有结果码的失败收口：stderr 一行原因（同 outputs.message），outputs 并上 extra
// （如命中信息），再按结果码留证。
func failure(op *adb.OpContext, code, message string, extra map[string]string, last screen.Snapshot) adb.OpResult {
	outputs := map[string]string{}
	for key, value := range extra {
		outputs[key] = value
	}
	attachElements(outputs, last)
	if keepsScreenshot(code) {
		path, note := screenshot(op)
		outputs["screenshot_path"] = path
		message += "；" + note
	}
	return failResult(op, code, message, outputs)
}

// attachElements 在 outputs 还没有元素摘要时，补上最后一帧的（截到输出上限）。
func attachElements(outputs map[string]string, last screen.Snapshot) {
	if outputs["elements"] != "" && outputs["elements"] != "[]" {
		return
	}
	if len(last.Elements) == 0 {
		return
	}
	els, _ := screen.Limit(last.Elements)
	outputs["elements"] = screen.MarshalElements(els)
}

// aborted 是 ctx 结束的收口。用户取消、外部超时原样交 OpContext.Result（退出码 -1、不带
// code，也不再打扰设备）；只有动作超时封顶先到期（Result 归成 TIMEOUT）才留证——那一刻的
// 屏幕正是要看的。留证附注要并在结果行里，而 Result 会当场发这一行，所以先静音收口、
// 补完再发。
func aborted(op *adb.OpContext, err error, last screen.Snapshot) adb.OpResult {
	if !errors.Is(err, context.DeadlineExceeded) || !op.CapFired() {
		return op.Result(err)
	}
	quiet := *op
	quiet.Emit = nil
	res := quiet.Result(err)
	attachElements(res.Outputs, last)
	path, note := screenshot(op)
	res.Outputs["screenshot_path"] = path
	res.Stderr += "；" + note
	res.Outputs["message"] = res.Stderr
	op.EmitStderr(res.Stderr)
	return res
}

// screenshot 截一张现场图，返回 (文件路径, 进结果行的附注)。截不成时路径为空、附注写明
// 原因——附注接在主原因后面，所以主结果码始终是那一行的主角。
func screenshot(op *adb.OpContext) (path, note string) {
	if op.Ctx.Err() != nil && !op.CapFired() {
		return "", "现场截图未留存（操作已被取消或超时打断）"
	}
	shot := *op
	shot.Timeout = evidenceBudget
	base := op.Ctx
	if op.Ctx.Err() != nil {
		// 动作超时封顶先到期：op 的 ctx 已经到点，留证换一个不受它影响的
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, evidenceBudget)
	defer cancel()
	shot.Ctx = ctx

	path, err := screencap.Save(&shot)
	switch {
	case err == nil:
		return path, "现场截图：" + path
	case errors.Is(err, context.DeadlineExceeded):
		return "", "现场截图未留存（截屏超时）"
	case errors.Is(err, context.Canceled):
		return "", "现场截图未留存（操作已被取消）"
	}
	return "", "现场截图未留存（" + strings.TrimPrefix(err.Error(), "截图失败: ") + "）"
}
