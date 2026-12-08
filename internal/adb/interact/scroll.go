package interact

import (
	"errors"
	"fmt"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
)

// scrollConfig 是一次滚动查找的参数：direction 是内容方向；text 非空是「滚到它出现」，为空是
// 「滚到边缘」；maxSwipes 是滑动次数上限；ratio / durationMS 是每次滑动的行程占比与时长；
// wait 是滑完到下一次读屏之间的等待。
type scrollConfig struct {
	direction  string
	text       string
	maxSwipes  int
	ratio      float64
	durationMS int
	wait       time.Duration
}

// DefaultMaxSwipes 是滚动查找默认最多滑几次。
const DefaultMaxSwipes = 10

// maxReadFailures 是滚动查找允许连续读屏失败的上限：过了就是读屏本身坏了，不是没找到。
const maxReadFailures = 3

// scrollResult 是 scrollUntil 的结果：swipes 是实际滑动次数，last 是最后读到的一帧。
// 找文本时 target 是找到的元素、hits 是全部命中；找边缘时 edge 为 true。
// fail 非空即失败结论。
type scrollResult struct {
	target screen.ScreenElement
	hits   []screen.ScreenElement
	last   screen.Snapshot
	swipes int
	edge   bool
	fail   *outcome
}

// subject 是这次滚动查找的可读名（「滚动查找「目标」」/「向下滑动找边缘」），进进度行与结论。
func (cfg scrollConfig) subject() string {
	if cfg.text == "" {
		return "向" + contentWord(cfg.direction) + "滚动找边缘"
	}
	return fmt.Sprintf("滚动查找「%s」", cfg.text)
}

// scrollUntil 边滚动边读屏，直到达成 cfg 描述的目标：
//   - 找文本（cfg.text 非空）：任何一帧里出现匹配的元素即停，不再滑；
//   - 找边缘（cfg.text 为空）：滑过至少一次之后，相邻两帧签名相同（画面没被这次滑动改变）
//     即视为到边；
//   - 已滑满 cfg.maxSwipes 仍没达成 → TIMEOUT；
//   - 读屏失败的那一轮不滑（看不清画面就滑是盲滑）：等一会儿重读，连续 maxReadFailures 次
//     读不成 → ADB_ERROR。
//
// doSwipe 执行一次滑动，它的错误（含 ctx 结束）原样上抛；等待中 ctx 结束同样原样返回。
func scrollUntil(op *adb.OpContext, c clock, src source, cfg scrollConfig, doSwipe func(Swipe) error) (scrollResult, error) {
	var res scrollResult
	subject := cfg.subject()

	previous, hasPrevious := "", false // 上一帧好画面的签名（找边缘用）
	failures := 0                      // 连续读屏失败次数
	for {
		frame, err := src(op)
		if err != nil {
			if op.Ctx.Err() != nil {
				return res, err
			}
			var f *adb.Failure
			if errors.As(err, &f) && f.Code == adb.CodeDeviceOffline {
				res.fail = &outcome{Done: true, Code: f.Code, Message: f.Message}
				return res, nil
			}
			failures++
			if failures >= maxReadFailures {
				res.fail = &outcome{Done: true, Code: adb.CodeADBError, Message: fmt.Sprintf(
					"%s：连续 %d 轮读屏失败，已滑 %d 次，最后一次: %v", subject, failures, res.swipes, err)}
				return res, nil
			}
			op.EmitProgress(fmt.Sprintf("%s：第 %d 次读屏失败，重试（%v）", subject, failures, err))
			if err := c.wait(cfg.wait); err != nil {
				return res, err
			}
			continue
		}
		failures = 0
		res.last = frame

		if cfg.text != "" {
			res.hits = screen.Match(frame.Elements, screen.MatchSpec{Text: cfg.text})
			if len(res.hits) > 0 {
				res.target = res.hits[0]
				return res, nil
			}
		} else {
			sig := screen.Signature(frame.Elements)
			if hasPrevious && sig == previous {
				res.edge = true
				return res, nil
			}
			previous, hasPrevious = sig, true
		}

		if res.swipes >= cfg.maxSwipes {
			unmet := "仍没找到"
			if cfg.text == "" {
				unmet = "画面仍在变，没到边"
			}
			res.fail = &outcome{Done: true, Code: adb.CodeTimeout, Message: fmt.Sprintf(
				"%s超时：已滑 %d 次（上限 MAX_SWIPES=%d）%s", subject, res.swipes, cfg.maxSwipes, unmet)}
			return res, nil
		}

		s, err := ScrollVector(viewportOf(frame), cfg.direction, cfg.ratio)
		if err != nil {
			return res, err
		}
		s.DurationMS = cfg.durationMS
		if err := doSwipe(s); err != nil {
			return res, err
		}
		res.swipes++
		op.EmitProgress(fmt.Sprintf("%s：已滑 %d 次（最多 %d 次）", subject, res.swipes, cfg.maxSwipes))
		if err := c.wait(cfg.wait); err != nil {
			return res, err
		}
	}
}

// viewportOf 取手势可用的视口：读屏快照的根节点包围盒，快照没带时用画面尺寸。
func viewportOf(snap screen.Snapshot) adb.TreeBounds {
	if snap.Viewport.Width() > 0 && snap.Viewport.Height() > 0 {
		return snap.Viewport
	}
	return adb.TreeBounds{Right: snap.Width, Bottom: snap.Height}
}
