package interact

import (
	"fmt"
	"strings"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
)

// source 是一轮读屏：返回这一帧的元素快照，或这一次读屏的失败。
type source = func(*adb.OpContext) (screen.Snapshot, error)

// locateResult 是 locate 的结果：命中时 target 是要点的那个元素、hits 是全部命中；
// fail 非空即失败结论。last 是最后读到的一帧（一轮都没读成时为零值），rounds 是读屏次数。
type locateResult struct {
	target screen.ScreenElement
	hits   []screen.ScreenElement
	last   screen.Snapshot
	rounds int
	fail   *outcome
}

// locate 在 timeout 内反复读屏，定出要点的那个元素：
//   - 无命中：继续等；到点仍无 → TIMEOUT；
//   - 多个命中且未给 INDEX（index 为 0）：不知道点哪个 → AMBIGUOUS_TARGET，当轮即报；
//   - INDEX 超出命中数 → INVALID_PARAM，当轮即报；
//   - 恰好一个命中，或 INDEX 指定得到 → 结束，target 是它的可见中心所在元素。
func locate(op *adb.OpContext, c clock, src source, spec screen.MatchSpec, index int, timeout, interval time.Duration) (locateResult, error) {
	var res locateResult
	waiting := fmt.Sprintf("等待「%s」出现", spec.Text)

	// 设备离线这类结论由 poll 直接给出、不经过判定，所以轮数记在读屏这一侧。
	counting := func(rop *adb.OpContext) (screen.Snapshot, error) {
		res.rounds++
		return src(rop)
	}

	o, err := poll(op, c, counting, waiting+"失败", c.now().Add(timeout), interval,
		func(a attempt[screen.Snapshot]) outcome {
			if a.Err != nil {
				return outcome{Progress: fmt.Sprintf("%s：第 %d 轮读屏失败，重试（%v）", waiting, a.Round, a.Err)}
			}
			res.last = a.Frame
			res.hits = screen.Match(a.Frame.Elements, spec)
			switch {
			case len(res.hits) == 0:
				return outcome{Progress: fmt.Sprintf("%s：第 %d 轮还没出现（屏幕上 %d 个元素）", waiting, a.Round, len(a.Frame.Elements))}
			case len(res.hits) > 1 && index == 0:
				res.fail = &outcome{Code: adb.CodeAmbiguousTarget, Message: fmt.Sprintf(
					"「%s」匹配到 %d 个元素，不知道点哪个：%s；用 EXACT=true 精确匹配，或用 INDEX 指定第几个（从 1 起）",
					spec.Text, len(res.hits), candidates(res.hits))}
			case index > len(res.hits):
				res.fail = &outcome{Code: adb.CodeInvalidParam,
					Message: fmt.Sprintf("INDEX=%d 超出命中数（%d 个）", index, len(res.hits))}
			}
			if res.fail != nil {
				res.fail.Done = true
				return *res.fail
			}
			res.target, _ = screen.At(res.hits, max(index, 1))
			return outcome{Done: true}
		},
		func(tr trace) outcome {
			res.fail = &outcome{Done: true, Code: adb.CodeTimeout, Message: fmt.Sprintf(
				"%s超时（时限 %s，共 %d 轮读屏）：最后一帧的 %d 个元素里没有匹配",
				waiting, secs(timeout), tr.Rounds, len(res.last.Elements))}
			return *res.fail
		})
	if err == nil && o.Code != "" && res.fail == nil {
		res.fail = &o
	}
	return res, err
}

// describe 是元素的可读名：文本，其次 resource-id，最后 class 短名。
func describe(el screen.ScreenElement) string {
	switch {
	case el.Text != "":
		return el.Text
	case el.ResourceID != "":
		return el.ResourceID
	}
	return el.ClassName
}

// candidates 把命中元素列成「el_02「设置」、el_05「系统设置」」，最多列 5 个。
func candidates(els []screen.ScreenElement) string {
	els = els[:min(len(els), 5)]
	parts := make([]string, len(els))
	for i, el := range els {
		parts[i] = fmt.Sprintf("%s「%s」", el.ID, describe(el))
	}
	return strings.Join(parts, "、")
}
