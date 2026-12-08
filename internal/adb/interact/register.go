package interact

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
)

func init() {
	adb.RegisterOperation("tap", handleTap)
	adb.RegisterOperation("tap-text", handleTapText)
	adb.RegisterOperation("swipe", handleSwipe)
	adb.RegisterOperation("scroll", handleScroll)
	adb.RegisterOperation("press-key", handlePressKey)
	adb.RegisterOperation("launch-app", handleLaunchApp)
	adb.RegisterOperation("wait-for-text", handleWaitForText)
	adb.RegisterOperation("wait-for-app", handleWaitForApp)
	adb.RegisterOperation("wait-stable", handleWaitStable)
	adb.RegisterOperation("scroll-until", handleScrollUntil)
}

// okResult 是成功收口：发一行结果到 stdout，outputs 带 code=OK、message 与 extra。
func okResult(op *adb.OpContext, message string, extra map[string]string) adb.OpResult {
	op.EmitStdout(message)
	outputs := map[string]string{"code": adb.CodeOK, "message": message}
	for key, value := range extra {
		outputs[key] = value
	}
	return adb.OpResult{ExitCode: 0, Outputs: outputs}
}

// failResult 是带结果码的失败收口（同 adb.FailResult：stderr 一行、退出码按结果码），
// outputs 再并上 extra（如命中信息）。
func failResult(op *adb.OpContext, code, message string, extra map[string]string) adb.OpResult {
	res := adb.FailResult(op, code, message)
	for key, value := range extra {
		res.Outputs[key] = value
	}
	return res
}

// pointOutputs 把坐标写成 target_x / target_y：各操作回带坐标用的是同一对键。
func pointOutputs(x, y int) map[string]string {
	return map[string]string{"target_x": strconv.Itoa(x), "target_y": strconv.Itoa(y)}
}

// handleTap 按坐标点击；DURATION_MS > 0 是长按。
func handleTap(op *adb.OpContext) adb.OpResult {
	x, y, err := pointParams(op, "X", "Y")
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	// DURATION_MS 留空是普通点击；给了就是长按，至少 1ms（与 swipe 的时长同一口径）
	duration := 0
	if op.ParamStr("DURATION_MS") != "" {
		if duration, err = op.ParamInt("DURATION_MS", 0, 1); err != nil {
			return finish(op, err, screen.Snapshot{})
		}
	}
	if err := tap(op, x, y, duration); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if duration > 0 {
		return okResult(op, fmt.Sprintf("已长按 %d,%d（按住 %dms）", x, y, duration), pointOutputs(x, y))
	}
	return okResult(op, fmt.Sprintf("已点击 %d,%d", x, y), pointOutputs(x, y))
}

// pointParams 取一对必填的坐标参数 xKey / yKey（缺失或为负 → INVALID_PARAM，原因点名）。
func pointParams(op *adb.OpContext, xKey, yKey string) (int, int, error) {
	x, err := op.ParamInt(xKey, -1, 0)
	if err != nil {
		return 0, 0, err
	}
	y, err := op.ParamInt(yKey, -1, 0)
	if err != nil {
		return 0, 0, err
	}
	if x < 0 || y < 0 {
		return 0, 0, adb.NewFailure(adb.CodeInvalidParam, "%s、%s 必填：屏幕坐标（读屏输出的元素中心）", xKey, yKey)
	}
	return x, y, nil
}

// handleTapText 在时限内反复读屏，等到 TEXT 匹配的元素就点它的可见中心。多个命中且未给
// INDEX 时不点（AMBIGUOUS_TARGET）：宁可失败，也不悄悄点到同文案的别的元素上。
func handleTapText(op *adb.OpContext) adb.OpResult {
	text := op.ParamStr("TEXT")
	if text == "" {
		return finish(op, adb.NewFailure(adb.CodeInvalidParam, "TEXT 必填：要点击的元素文本（默认包含匹配，EXACT=true 精确匹配）"), screen.Snapshot{})
	}
	// INDEX 留空 = 0：必须唯一命中；给了则从 1 起在命中里取第几个。
	index, err := op.ParamInt("INDEX", 0, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	timeout, err := op.ParamSeconds("TIMEOUT_S", 5)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	interval, err := op.ParamSeconds("POLL_INTERVAL_S", 0.5)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	op, cancel := op.WithCap()
	defer cancel()
	spec := screen.MatchSpec{Text: text, Exact: op.ParamBool("EXACT")}
	res, err := locate(op, realClock(op.Ctx), readScreen, spec, index, timeout, interval)
	if err != nil {
		return finish(op, err, res.last)
	}
	if res.fail != nil {
		return failure(op, res.fail.Code, res.fail.Message, hitOutputs(res.target, res.hits), res.last)
	}
	if err := tap(op, res.target.Bounds.CX, res.target.Bounds.CY, 0); err != nil {
		return finish(op, err, res.last)
	}
	target := res.target
	return okResult(op, fmt.Sprintf("已点击「%s」（%s，中心 %d,%d）", target.Text, target.ID, target.Bounds.CX, target.Bounds.CY),
		hitOutputs(target, res.hits))
}

// handleWaitForText 等某个文本出现在屏幕上：只等不点，交回时屏幕上已经有它。问的是
// 「出现了没」，所以匹配到多处也算等到（目标取第一个）——与按文本点击的「必须唯一」不同，
// 点下去之前才需要分清点哪个。等待类默认等得比按文本点击久：页面加载、应用启动都慢。
func handleWaitForText(op *adb.OpContext) adb.OpResult {
	text := op.ParamStr("TEXT")
	if text == "" {
		return finish(op, adb.NewFailure(adb.CodeInvalidParam, "TEXT 必填：要等待的元素文本（默认包含匹配，EXACT=true 精确匹配）"), screen.Snapshot{})
	}
	timeout, err := op.ParamSeconds("TIMEOUT_S", 20)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	interval, err := op.ParamSeconds("POLL_INTERVAL_S", 0.5)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	op, cancel := op.WithCap()
	defer cancel()
	// index=1：有命中即结束，目标取第一个
	spec := screen.MatchSpec{Text: text, Exact: op.ParamBool("EXACT")}
	res, err := locate(op, realClock(op.Ctx), readScreen, spec, 1, timeout, interval)
	if err != nil {
		return finish(op, err, res.last)
	}
	if res.fail != nil {
		return failure(op, res.fail.Code, res.fail.Message, hitOutputs(res.target, res.hits), res.last)
	}
	target := res.target
	return okResult(op, fmt.Sprintf("「%s」已出现（%s，中心 %d,%d，共 %d 轮读屏）",
		target.Text, target.ID, target.Bounds.CX, target.Bounds.CY, res.rounds),
		hitOutputs(target, res.hits))
}

// handleWaitForApp 等指定包名到前台：任何一块屏的前台属于它即结束（多屏车机应用可能起在
// 副屏上）。前台判定与 foreground-info 同一解析来源。
func handleWaitForApp(op *adb.OpContext) adb.OpResult {
	pkg := op.ParamStr("PACKAGE")
	if pkg == "" {
		return finish(op, adb.NewFailure(adb.CodeInvalidParam, "PACKAGE 必填：要等到前台的应用包名"), screen.Snapshot{})
	}
	timeout, err := op.ParamSeconds("TIMEOUT_S", 20)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	interval, err := op.ParamSeconds("POLL_INTERVAL_S", 0.5)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	op, cancel := op.WithCap()
	defer cancel()
	res, err := awaitApp(op, realClock(op.Ctx), foregroundActivity, pkg, timeout, interval)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if res.fail != nil {
		return failure(op, res.fail.Code, res.fail.Message, nil, screen.Snapshot{})
	}
	a := res.activity
	return okResult(op, fmt.Sprintf("%s 已在前台（%s，Task #%s，共 %d 轮）", a.Package, a.Component, a.TaskID, res.rounds), nil)
}

// handleWaitStable 等界面稳定：画面连续 QUIET_MS 不再变化才算稳，交回的那一帧可以放心
// 当作「加载完了」的画面去读、去点。全程空树（屏幕上没有可感知的元素）不算稳定。
func handleWaitStable(op *adb.OpContext) adb.OpResult {
	timeout, err := op.ParamSeconds("TIMEOUT_S", 15)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	quietMS, err := op.ParamInt("QUIET_MS", 800, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	interval, err := op.ParamSeconds("POLL_INTERVAL_S", 0.5)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	op, cancel := op.WithCap()
	defer cancel()
	quiet := time.Duration(quietMS) * time.Millisecond
	res, err := awaitStable(op, realClock(op.Ctx), readScreen, timeout, quiet, interval)
	if err != nil {
		return finish(op, err, res.frame)
	}
	if res.fail != nil {
		return failure(op, res.fail.Code, res.fail.Message, nil, res.frame)
	}
	els, _ := screen.Limit(res.frame.Elements)
	return okResult(op, fmt.Sprintf("界面已稳定：画面连续 %s 未变（要求 %dms），共 %d 轮读屏，%d 个元素",
		secs(res.quiet), quietMS, res.rounds, len(res.frame.Elements)),
		map[string]string{"elements": screen.MarshalElements(els)})
}

// handleScrollUntil 边滚动边读屏找东西：给了 TARGET_TEXT 是「滚到它出现」，命中即停并把
// 它的中心写进 outputs；不给是「滚到边缘」，滑到画面不再变化为止。滑满 MAX_SWIPES 仍没
// 达成 → TIMEOUT。先验参数再看设备：参数错了不该白滑一趟。
func handleScrollUntil(op *adb.OpContext) adb.OpResult {
	direction := op.ParamStr("DIRECTION")
	if _, _, err := scrollAxis(direction); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	maxSwipes, err := op.ParamInt("MAX_SWIPES", DefaultMaxSwipes, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	ratio, err := op.ParamFloat("DISTANCE_RATIO", DefaultDistanceRatio)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	duration, err := op.ParamInt("DURATION_MS", DefaultDurationMS, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	waitMS, err := op.ParamInt("WAIT_AFTER_SWIPE_MS", DefaultSettleMS, 0)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	op, cancel := op.WithCap()
	defer cancel()
	cfg := scrollConfig{
		direction: direction, text: op.ParamStr("TARGET_TEXT"), maxSwipes: maxSwipes,
		ratio: ratio, durationMS: duration, wait: time.Duration(waitMS) * time.Millisecond,
	}
	res, err := scrollUntil(op, realClock(op.Ctx), readScreen, cfg, func(s Swipe) error { return swipe(op, s) })
	if err != nil {
		return finish(op, err, res.last)
	}
	if res.fail != nil {
		return failure(op, res.fail.Code, res.fail.Message, scrollOutputs(res), res.last)
	}
	done := fmt.Sprintf("已到边，滑动 %d 次", res.swipes)
	if cfg.text != "" {
		done = fmt.Sprintf("已出现，滑动 %d 次（%s，中心 %d,%d）", res.swipes, res.target.ID, res.target.Bounds.CX, res.target.Bounds.CY)
	}
	return okResult(op, cfg.subject()+"："+done, scrollOutputs(res))
}

// scrollOutputs 是滚动查找的结果：滑动次数；找到文本时再带命中信息。
func scrollOutputs(res scrollResult) map[string]string {
	outputs := map[string]string{"swipes": strconv.Itoa(res.swipes)}
	if res.target.ID != "" {
		for key, value := range hitOutputs(res.target, res.hits) {
			outputs[key] = value
		}
	}
	return outputs
}

// readScreen 读一帧全量元素（poll 的观测函数）。
func readScreen(op *adb.OpContext) (screen.Snapshot, error) {
	return screen.Read(op, screen.Filter{})
}

// hitOutputs 是命中信息：匹配数与命中列表；定了目标时再带目标的编号、文本与可见中心。
// target 的 ID 为空表示没定目标（还没出现）。
func hitOutputs(target screen.ScreenElement, hits []screen.ScreenElement) map[string]string {
	els, _ := screen.Limit(hits)
	outputs := map[string]string{
		"matched_count": strconv.Itoa(len(hits)),
		"elements":      screen.MarshalElements(els),
	}
	if target.ID != "" {
		outputs["target_id"] = target.ID
		outputs["target_text"] = target.Text
		for key, value := range pointOutputs(target.Bounds.CX, target.Bounds.CY) {
			outputs[key] = value
		}
	}
	return outputs
}

// handleSwipe 按显式坐标滑动，滑完等界面安定（WAIT_AFTER_MS，默认不等）再交回。
func handleSwipe(op *adb.OpContext) adb.OpResult {
	x1, y1, err := pointParams(op, "X1", "Y1")
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	x2, y2, err := pointParams(op, "X2", "Y2")
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	duration, err := op.ParamInt("DURATION_MS", DefaultDurationMS, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	wait, err := waitAfter(op, 0)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	s := Swipe{X1: x1, Y1: y1, X2: x2, Y2: y2, DurationMS: duration}
	if err := swipe(op, s); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if err := settle(op, wait); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	return okResult(op, fmt.Sprintf("已滑动 %s（%dms）", s, s.DurationMS), nil)
}

// handleScroll 按方向滚动一屏的一部分：行程 = DISTANCE_RATIO × 视口对应边长，所以同一个
// 动作在不同分辨率的设备上比例一致。视口取读屏快照的根节点包围盒，画面在动读不到时
// 回退 wm size。滑完默认等 400ms 让列表的惯性滚动与重绘结束。
func handleScroll(op *adb.OpContext) adb.OpResult {
	direction := op.ParamStr("DIRECTION")
	// 先验参数再看设备：参数错了不该白跑一趟读屏
	if _, _, err := scrollAxis(direction); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	ratio, err := op.ParamFloat("DISTANCE_RATIO", DefaultDistanceRatio)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	duration, err := op.ParamInt("DURATION_MS", DefaultDurationMS, 1)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	wait, err := waitAfter(op, DefaultSettleMS*time.Millisecond)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}

	vp, err := screen.Viewport(op)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	s, err := ScrollVector(vp, direction, ratio)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	s.DurationMS = duration
	if err := swipe(op, s); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if err := settle(op, wait); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	return okResult(op, fmt.Sprintf("已向%s滚动（内容方向 %s）：手指 %s，%dms", contentWord(direction), direction, s, s.DurationMS), nil)
}

// contentWord 是方向的中文说法，进结果行。
func contentWord(direction string) string {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case DirUp:
		return "上"
	case DirLeft:
		return "左"
	case DirRight:
		return "右"
	}
	return "下"
}

// waitAfter 解析 WAIT_AFTER_MS（手势之后等界面安定的时长）：缺省取 def，0 = 不等。
func waitAfter(op *adb.OpContext, def time.Duration) (time.Duration, error) {
	ms, err := op.ParamInt("WAIT_AFTER_MS", int(def/time.Millisecond), 0)
	if err != nil {
		return 0, err
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// settle 等 wait 这么久再交回：列表的惯性滚动与重绘没结束就读屏，读到的是半路画面。
// ctx 结束提前返回其错误。
func settle(op *adb.OpContext, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-op.Ctx.Done():
		return op.Ctx.Err()
	case <-timer.C:
		return nil
	}
}

// handlePressKey 按一个键：KEYCODE 是具名键（back / home / enter …）或 Android 键码数字。
func handlePressKey(op *adb.OpContext) adb.OpResult {
	raw := op.ParamStr("KEYCODE")
	code, err := KeyCode(raw)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if err := keyevent(op, code); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	what := raw + "（键码 " + strconv.Itoa(code) + "）"
	if _, isCode := strconv.Atoi(raw); isCode == nil {
		what = "键码 " + raw
	}
	return okResult(op, "已按下 "+what, map[string]string{"keycode": strconv.Itoa(code)})
}

// handleLaunchApp 拉起应用：只给包名，先确认装了（没装 → TARGET_NOT_FOUND），再经 monkey
// 发启动意图，不用预知 Activity 组件名。
func handleLaunchApp(op *adb.OpContext) adb.OpResult {
	pkg := op.ParamStr("PACKAGE")
	if pkg == "" {
		return finish(op, adb.NewFailure(adb.CodeInvalidParam, "PACKAGE 必填：要拉起的应用包名"), screen.Snapshot{})
	}
	path, err := apkPath(op, pkg)
	if err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	if path == "" {
		return failure(op, adb.CodeTargetNotFound, fmt.Sprintf("设备上没有安装 %s（pm path 查不到）", pkg), nil, screen.Snapshot{})
	}
	if err := launch(op, pkg); err != nil {
		return finish(op, err, screen.Snapshot{})
	}
	return okResult(op, "已拉起 "+pkg, nil)
}
