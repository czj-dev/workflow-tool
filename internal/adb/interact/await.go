package interact

import (
	"fmt"
	"strings"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/foreground"
	"workflow-tool/internal/adb/screen"
)

// 等待类循环：骨架都是 poll（反复观测 → 判定 → 没结论等一会儿再来），这里只写各操作的
// 「这一轮算不算达成」与到点原因。

// ---------- wait-stable

// stableResult 是 awaitStable 的结果：成功时 frame 是稳定下来的那一帧；fail 非空即失败结论。
// rounds 是读屏次数，empty 是其中读到空树的轮数，quiet 是判定稳定时画面已连续未变的时长。
type stableResult struct {
	frame  screen.Snapshot
	rounds int
	empty  int
	quiet  time.Duration
	fail   *outcome
}

// awaitStable 在 timeout 内反复读屏，等画面连续 quiet 这么久不再变化：
//   - 与上一帧签名相同、且距这段静止画面的第一帧已满 quiet → 结束，frame 是这一帧；
//     只读到一帧不算（没有第二帧佐证）；
//   - 空树（屏幕上没有可感知的元素）说不清稳没稳定，不算静止；
//   - 空树与读屏失败的轮次都说不清画面变没变：静默从下一次读成重新数（到点前被时限
//     切断的那一轮不算：它什么都没看到）；
//   - 到点仍没满 → TIMEOUT，原因说明是一直在变、刚静止没多久，还是一直空树。
func awaitStable(op *adb.OpContext, c clock, src source, timeout, quiet, interval time.Duration) (stableResult, error) {
	var res stableResult
	signature, run := "", 0 // 当前这段静止画面的签名与已读到的帧数
	var since time.Time     // 这段静止画面第一帧的观测时刻

	// 设备离线这类结论由 poll 直接给出、不经过判定，所以轮数记在读屏这一侧。
	counting := func(rop *adb.OpContext) (screen.Snapshot, error) {
		res.rounds++
		return src(rop)
	}

	o, err := poll(op, c, counting, "等待界面稳定", c.now().Add(timeout), interval,
		func(a attempt[screen.Snapshot]) outcome {
			switch {
			case a.Err != nil && a.Expired:
				// 被时限切断的这一轮什么都没看到：不算画面变了，到点原因照旧按最后一段静止画面说
				return outcome{}
			case a.Err != nil:
				run = 0
				return outcome{Progress: fmt.Sprintf("等待界面稳定：第 %d 轮读屏失败，重试（%v）", a.Round, a.Err)}
			case len(a.Frame.Elements) == 0:
				run, res.empty = 0, res.empty+1
				return outcome{Progress: fmt.Sprintf("等待界面稳定：第 %d 轮屏幕上没有可感知的元素（空树不算稳定）", a.Round)}
			}
			res.frame = a.Frame
			if sig := screen.Signature(a.Frame.Elements); run == 0 || sig != signature {
				signature, run, since = sig, 1, c.now()
				return outcome{Progress: fmt.Sprintf("等待界面稳定：第 %d 轮画面有变化（%d 个元素），重新计时", a.Round, len(a.Frame.Elements))}
			}
			run++
			res.quiet = c.now().Sub(since)
			if res.quiet >= quiet {
				return outcome{Done: true}
			}
			return outcome{Progress: fmt.Sprintf("等待界面稳定：画面已连续 %s 未变（要满 %s）", secs(res.quiet), secs(quiet))}
		},
		func(tr trace) outcome {
			read := tr.Rounds - tr.Failures
			why := "界面一直在变"
			switch {
			case read == 1:
				why = "到点前只读到一帧，没有第二帧证明画面已静止"
			case res.empty == read:
				why = "屏幕上一直没有可感知的元素（空树不算稳定）"
			case run >= 2:
				why = fmt.Sprintf("画面到点前只静止了 %s，没满 %s", secs(c.now().Sub(since)), secs(quiet))
			}
			res.fail = &outcome{Done: true, Code: adb.CodeTimeout, Message: fmt.Sprintf(
				"等待界面稳定超时（时限 %s，共 %d 轮读屏）：%s", secs(timeout), tr.Rounds, why)}
			return *res.fail
		})
	if err == nil && o.Code != "" && res.fail == nil {
		res.fail = &o
	}
	return res, err
}

// ---------- wait-for-app

// appSource 是一轮前台观测：返回这一刻各块屏的前台 Activity（多屏车机每块屏一个），或这一次
// 观测的失败。
type appSource = func(*adb.OpContext) ([]foreground.ForegroundActivity, error)

// appResult 是 awaitApp 的结果：成功时 activity 是到前台的那个 Activity；fail 非空即失败
// 结论。seen 是最后一轮读到的前台 Activity，rounds 是观测次数。
type appResult struct {
	activity foreground.ForegroundActivity
	seen     []foreground.ForegroundActivity
	rounds   int
	fail     *outcome
}

// awaitApp 在 timeout 内反复读前台 Activity，任何一块屏的前台属于包 pkg 即结束；到点仍没来
// → TIMEOUT，原因点名最后一轮的前台应用（方便看出卡在哪个应用里）。读失败的轮次不算结论，
// 一轮都没读成则是读前台这件事本身坏了（ADB_ERROR），由 poll 统一收口。
func awaitApp(op *adb.OpContext, c clock, src appSource, pkg string, timeout, interval time.Duration) (appResult, error) {
	var res appResult
	waiting := fmt.Sprintf("等待 %s 到前台", pkg)

	counting := func(rop *adb.OpContext) ([]foreground.ForegroundActivity, error) {
		res.rounds++
		return src(rop)
	}

	o, err := poll(op, c, counting, waiting, c.now().Add(timeout), interval,
		func(a attempt[[]foreground.ForegroundActivity]) outcome {
			if a.Err != nil {
				return outcome{Progress: fmt.Sprintf("%s：第 %d 轮读取前台失败，重试（%v）", waiting, a.Round, a.Err)}
			}
			res.seen = a.Frame
			for _, top := range a.Frame {
				if top.Package == pkg {
					res.activity = top
					return outcome{Done: true}
				}
			}
			if len(a.Frame) == 0 {
				return outcome{Progress: fmt.Sprintf("%s：第 %d 轮没解析到前台 Activity", waiting, a.Round)}
			}
			return outcome{Progress: fmt.Sprintf("%s：第 %d 轮前台是 %s", waiting, a.Round, components(a.Frame))}
		},
		func(tr trace) outcome {
			why := "一直没解析到前台 Activity（没有前台应用，或系统版本低于 Android 10）"
			if len(res.seen) > 0 {
				why = "最后一轮的前台是 " + components(res.seen)
			}
			res.fail = &outcome{Done: true, Code: adb.CodeTimeout, Message: fmt.Sprintf(
				"%s超时（时限 %s，共 %d 轮）：%s", waiting, secs(timeout), tr.Rounds, why)}
			return *res.fail
		})
	if err == nil && o.Code != "" && res.fail == nil {
		res.fail = &o
	}
	return res, err
}

// foregroundActivity 读这一刻各块屏的前台 Activity（awaitApp 的观测函数）：采集与解析和
// foreground-info 同一来源。
func foregroundActivity(op *adb.OpContext) ([]foreground.ForegroundActivity, error) {
	dump, err := foreground.ActivityDump(op)
	if err != nil {
		return nil, err
	}
	return foreground.ParseTopActivities(dump), nil
}

// components 把各块屏的前台 Activity 列成「a/.X、b/.Y」，最多列 5 个。
func components(tops []foreground.ForegroundActivity) string {
	comps := make([]string, 0, min(len(tops), 5))
	for _, top := range tops[:min(len(tops), 5)] {
		comps = append(comps, top.Component)
	}
	return strings.Join(comps, "、")
}
