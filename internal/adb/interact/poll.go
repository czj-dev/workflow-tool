package interact

import (
	"context"
	"errors"
	"fmt"
	"time"

	"workflow-tool/internal/adb"
)

// 等待类操作（按文本点击 / 等文本 / 等稳定 / 滚动查找）都是「反复读屏 → 判定 → 没结论就
// 等一会儿再来」的同一个骨架。骨架收在 poll 里，各操作只写「这一轮算不算达成」。

// clock 是轮询循环的时间来源：now 报当前时间，wait 睡 d（ctx 结束时提前返回其错误）。
// 真实运行用 realClock；测试用虚拟时钟，把「等 5 秒」瞬间拨过去。
type clock struct {
	now  func() time.Time
	wait func(d time.Duration) error
}

// realClock 是走真实时间的时钟。
func realClock(ctx context.Context) clock {
	return clock{
		now: time.Now,
		wait: func(d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		},
	}
}

// outcome 是一轮判定或到点后的结论。Done 为 true 即结束循环：Code 为空表示成功，
// 否则是失败结果码，Message 是一行可读结论。未结束时 Progress 是这一轮的进度行（可空）。
type outcome struct {
	Done     bool
	Code     string
	Message  string
	Progress string
}

// attempt 是一轮观测：Frame 是这一轮读到的画面（Err 非空时为零值），Round 从 1 起。
// Expired 表示这一轮拖到了时限被切断（Err 非空）：它没来得及看到画面，不是对画面的观测。
type attempt[T any] struct {
	Frame   T
	Err     error
	Round   int
	Expired bool
}

// trace 是到点时的账：共观测了几轮、失败几轮、最后一次真正读到的观测错误。
type trace struct {
	Rounds   int
	Failures int
	LastErr  error
}

// withBudget 返回 op 的副本，ctx 限住 budget 这么久（其余字段原样），调用方负责 cancel。
func withBudget(op *adb.OpContext, budget time.Duration) (*adb.OpContext, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(op.Ctx, budget)
	bounded := *op
	bounded.Ctx = ctx
	return &bounded, cancel
}

// errCutByDeadline 是一轮读屏拖到时限仍没返回时的占位原因，只在没读到任何真实原因时才报它。
var errCutByDeadline = errors.New("读屏拖到时限仍没返回（设备卡住，或 TIMEOUT_S 短于一轮读屏的耗时）")

// poll 在 deadline 前反复调用 src 观测，每轮把结果交给 decide：
//   - decide 返回 Done → 立即结束（成功或失败）；
//   - 否则发一行进度（Progress 非空时），等 interval 后进下一轮；
//   - 这一轮拖到了时限，或等完 interval 就该到点 → 不再等，交给 onDeadline 兜底（通常是 TIMEOUT）。
//
// 观测失败的轮次不算结论（启动动画期间 uiautomator 拿不到 idle 很常见），记进 trace 后
// 照常进下一轮；到点时一轮都没读成，则是读屏本身坏了，以 ADB_ERROR 结束，并把最后一次
// 真正读到的失败原因接在 subject 后面。到点前最后一轮只剩一点预算、被时限切断，这不算新的
// 失败原因（它只是没来得及复现），不覆盖此前读到的原因。
//
// 两种情况立即结束：DEVICE_OFFLINE（设备都没了，再等也不会好）与 ctx 结束（用户取消 /
// 动作超时封顶），后者原样返回 err。
func poll[T any](op *adb.OpContext, c clock, src func(*adb.OpContext) (T, error), subject string,
	deadline time.Time, interval time.Duration,
	decide func(attempt[T]) outcome, onDeadline func(tr trace) outcome) (outcome, error) {
	var tr trace
	for {
		// 每轮观测的预算是「离 deadline 还剩多久」：单次读屏卡住不能把 TIMEOUT_S 拖成 command.timeout。
		// 预算按 c.now() 算而不是钉死绝对时刻，虚拟时钟下才不会被真实时间抢先判超时。
		rop, cancel := withBudget(op, deadline.Sub(c.now()))
		frame, err := src(rop)
		roundExpired := rop.Ctx.Err() != nil && op.Ctx.Err() == nil
		cancel()
		tr.Rounds++
		if err != nil {
			if !roundExpired && op.Ctx.Err() != nil {
				return outcome{}, err
			}
			var f *adb.Failure
			if errors.As(err, &f) && f.Code == adb.CodeDeviceOffline {
				return outcome{Done: true, Code: f.Code, Message: f.Message}, nil
			}
			if roundExpired {
				if tr.LastErr == nil {
					tr.LastErr = errCutByDeadline
				}
				err = tr.LastErr
			} else {
				tr.LastErr = err
			}
			tr.Failures++
		}

		o := decide(attempt[T]{Frame: frame, Err: err, Round: tr.Rounds, Expired: roundExpired})
		if o.Done {
			return o, nil
		}
		if roundExpired || !c.now().Add(interval).Before(deadline) {
			break
		}
		if o.Progress != "" {
			op.EmitProgress(o.Progress)
		}
		if err := c.wait(interval); err != nil {
			return outcome{}, err
		}
	}

	if tr.Failures == tr.Rounds {
		return outcome{Done: true, Code: adb.CodeADBError,
			Message: fmt.Sprintf("%s：共 %d 轮观测全部失败，最后一次: %v", subject, tr.Rounds, tr.LastErr)}, nil
	}
	return onDeadline(tr), nil
}

// secs 把时长写成 compact 的秒（5s / 0.5s），进原因与输出。
func secs(d time.Duration) string {
	return fmt.Sprintf("%gs", d.Seconds())
}

// held 是实测出来的静止时长，截到 0.1s 再印（2.709092166s → 2.7s）：实测值带纳秒余数，原样印是
// 噪声。只舍不入——「只静止了 2.79s，没满 2.8s」四舍五入会印成「2.8s … 没满 2.8s」，自相矛盾。
func held(d time.Duration) string {
	return secs(d / (100 * time.Millisecond) * (100 * time.Millisecond))
}
