package interact

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
	"workflow-tool/internal/adb/uidump"
)

// 轮询循环的用例不起 adb：时间由虚拟时钟驱动，读屏结果是一段按顺序回放的帧序列，
// 所以「第 3 轮才出现」「到点仍没出现」都是瞬间跑完的确定性用例。

// fakeClock 是虚拟时钟：wait 直接把时间拨快。
type fakeClock struct{ now time.Time }

func (c *fakeClock) clock() clock {
	return clock{
		now:  func() time.Time { return c.now },
		wait: func(d time.Duration) error { c.now = c.now.Add(d); return nil },
	}
}

// observation 是脚本里的一次读屏：一帧（err 为 nil）或一次失败。
type observation struct {
	snap screen.Snapshot
	err  error
}

func frame(els ...screen.ScreenElement) observation {
	return observation{snap: screen.Snapshot{Width: 1920, Height: 1080, Elements: els}}
}

func failed(msg string) observation {
	return observation{err: adb.NewFailure(adb.CodeADBError, "uiautomator dump 失败: %s", msg)}
}

// playback 按调用顺序回放一段读屏序列；放完后重复最后一项（界面不再变化）。
func playback(obs ...observation) source {
	i := 0
	return func(*adb.OpContext) (screen.Snapshot, error) {
		o := obs[min(i, len(obs)-1)]
		i++
		return o.snap, o.err
	}
}

func el(id, text string, cx, cy int) screen.ScreenElement {
	return screen.ScreenElement{ID: id, Text: text, ClassName: "Button", Clickable: true,
		Bounds: screen.Bounds{CX: cx, CY: cy}}
}

// newLoop 造一个记下进度行的 OpContext 与一个从 0 点出发的虚拟时钟。
func newLoop(t *testing.T) (*adb.OpContext, *fakeClock, *[]string) {
	t.Helper()
	var progress []string
	op := &adb.OpContext{Ctx: context.Background(), Operation: "tap-text",
		Emit: func(stream, line string) {
			if stream != "progress" {
				t.Errorf("轮询期间只该发进度行，收到了 %s: %s", stream, line)
			}
			progress = append(progress, line)
		}}
	return op, &fakeClock{now: time.Unix(1_700_000_000, 0)}, &progress
}

// 目标第 3 轮才出现：前两轮干等，命中即结束，点到的是那一轮里的元素。
func TestLocateWaitsForTarget(t *testing.T) {
	op, c, progress := newLoop(t)
	target := el("el_02", "设置", 1740, 110)
	src := playback(frame(el("el_01", "加载中", 960, 540)), frame(el("el_01", "加载中", 960, 540)), frame(el("el_01", "加载中", 960, 540), target))

	res, err := locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail != nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.target != target || res.rounds != 3 || c.now.Sub(time.Unix(1_700_000_000, 0)) != time.Second {
		t.Fatalf("target=%+v rounds=%d elapsed=%v", res.target, res.rounds, c.now.Sub(time.Unix(1_700_000_000, 0)))
	}
	// 每轮一行进度，原地刷新
	if len(*progress) != 2 || !strings.Contains((*progress)[1], "2") {
		t.Fatalf("progress = %q", *progress)
	}
}

// 到点仍没出现：TIMEOUT；时间不超过 timeout，最后一帧留着（失败时带出元素摘要）。
func TestLocateTimesOut(t *testing.T) {
	op, c, _ := newLoop(t)
	start := c.now
	other := el("el_01", "别的", 960, 540)

	res, err := locate(op, c.clock(), playback(frame(other)), screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail == nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	// 原因是「等待…出现超时」，读起来是一句话
	if res.fail.Code != adb.CodeTimeout || !strings.Contains(res.fail.Message, "等待「设置」出现超时（时限 5s") {
		t.Fatalf("fail = %+v", res.fail)
	}
	// 0、0.5 … 4.5s 各读一轮：10 轮，最后一轮之后不再等
	if res.rounds != 10 || c.now.Sub(start) != 4500*time.Millisecond {
		t.Fatalf("rounds=%d elapsed=%v", res.rounds, c.now.Sub(start))
	}
	if len(res.last.Elements) != 1 || res.last.Elements[0].Text != "别的" {
		t.Fatalf("last frame should be kept for the failure summary: %+v", res.last.Elements)
	}
}

// 「设置」同时命中「设置」与「系统设置」：不给 INDEX 就不知道点哪个 → AMBIGUOUS_TARGET，
// 当轮立即结束（不再干等到超时）；原因里列出候选，方便挑 INDEX 或改用 EXACT。
func TestLocateAmbiguousTarget(t *testing.T) {
	op, c, _ := newLoop(t)
	first, second := el("el_02", "设置", 1740, 110), el("el_05", "系统设置", 320, 390)
	src := playback(frame(el("el_01", "PHONELINK", 320, 110), first, second))

	res, err := locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeAmbiguousTarget {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.rounds != 1 || len(res.hits) != 2 {
		t.Fatalf("rounds=%d hits=%v", res.rounds, res.hits)
	}
	for _, want := range []string{"2 个", "el_02", "设置", "el_05", "系统设置", "INDEX"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}

	// INDEX 指定第几个（从 1 起）即可消歧
	res, err = locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 2, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail != nil || res.target != second {
		t.Fatalf("INDEX=2: err=%v fail=%+v target=%+v", err, res.fail, res.target)
	}
}

// INDEX 超出命中数是参数错误（退出码 2），当轮即报。
func TestLocateIndexOutOfRange(t *testing.T) {
	op, c, _ := newLoop(t)
	src := playback(frame(el("el_02", "设置", 1740, 110), el("el_05", "系统设置", 320, 390)))

	res, err := locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 3, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeInvalidParam {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.rounds != 1 {
		t.Fatalf("rounds=%d, out-of-range INDEX should fail on the first round", res.rounds)
	}
}

// 读屏失败（启动动画期间 uiautomator 拿不到 idle 很常见）不是结论：接着等到时限。
func TestLocateToleratesReadFailures(t *testing.T) {
	op, c, progress := newLoop(t)
	target := el("el_02", "设置", 1740, 110)

	res, err := locate(op, c.clock(), playback(failed("could not get idle state"), failed("could not get idle state"), frame(target)),
		screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail != nil || res.target != target || res.rounds != 3 {
		t.Fatalf("err=%v fail=%+v target=%+v rounds=%d", err, res.fail, res.target, res.rounds)
	}
	// 失败的轮次也有进度行，用户看得到它在重试而不是卡死
	if len(*progress) != 2 || !strings.Contains((*progress)[0], "读屏失败") {
		t.Fatalf("progress = %q", *progress)
	}
}

// 一轮都没读成：这不是「等了很久没出现」，是读屏本身坏了 → ADB_ERROR，带上最后一次的原因。
func TestLocateAllReadsFailedIsADBError(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := locate(op, c.clock(), playback(failed("could not get idle state")), screen.MatchSpec{Text: "设置"}, 0, 2*time.Second, 500*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if !strings.Contains(res.fail.Message, "idle state") {
		t.Errorf("message %q should carry the last read error", res.fail.Message)
	}
}

// 设备离线后再等也不会好：立即以 DEVICE_OFFLINE 结束。
func TestLocateStopsOnDeviceOffline(t *testing.T) {
	op, c, _ := newLoop(t)
	offline := observation{err: adb.NewFailure(adb.CodeDeviceOffline, "error: device offline")}

	res, err := locate(op, c.clock(), playback(offline), screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeDeviceOffline || res.rounds != 1 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
	if c.now != time.Unix(1_700_000_000, 0) {
		t.Fatalf("must not keep waiting after the device went offline, clock advanced by %v", c.now.Sub(time.Unix(1_700_000_000, 0)))
	}
}

// 用户点「停止」：等待中的循环立刻以 ctx 错误结束，不产生结论。
func TestLocateStopsWhenCancelled(t *testing.T) {
	op, c, _ := newLoop(t)
	ctx, cancel := context.WithCancel(context.Background())
	op.Ctx = ctx
	cancelled := c.clock()
	cancelled.wait = func(time.Duration) error { cancel(); return ctx.Err() }

	res, err := locate(op, cancelled, playback(frame(el("el_01", "别的", 960, 540))), screen.MatchSpec{Text: "设置"}, 0, 5*time.Second, 500*time.Millisecond)
	if !errors.Is(err, context.Canceled) || res.fail != nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
}

// 读屏夹具 → 元素：tap-text 点的是元素的可见中心，所以 locate 的结果必须带着读屏算好的中心。
func TestLocateUsesVisibleCenterFromDump(t *testing.T) {
	op, c, _ := newLoop(t)
	tree, err := uidump.Parse(`<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" bounds="[0,0][1920,1080]">
		<node index="0" class="android.widget.TextView" text="半露出" bounds="[1820,520][2020,620]"/></node></hierarchy>`)
	if err != nil {
		t.Fatal(err)
	}
	snap := screen.Snapshot{Width: 1920, Height: 1080, Elements: screen.Flatten(tree, fullHD, screen.Filter{})}

	res, err := locate(op, c.clock(), func(*adb.OpContext) (screen.Snapshot, error) { return snap, nil },
		screen.MatchSpec{Text: "半露出"}, 0, time.Second, 100*time.Millisecond)
	if err != nil || res.fail != nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.target.Bounds.CX != 1870 || res.target.Bounds.CY != 570 {
		t.Fatalf("center = %d,%d, want the center of the visible part 1870,570", res.target.Bounds.CX, res.target.Bounds.CY)
	}
}

// 到点前最后一轮只剩一点预算、读屏被时限切断：这是时限造成的，不是新的失败原因，
// 报错时保留此前真正读到的失败（否则原因只剩一句「拖到时限」，看不出为什么读不了）。
func TestLocateKeepsRealErrorWhenLastRoundIsCut(t *testing.T) {
	op, c, _ := newLoop(t)
	reads := 0
	src := func(rop *adb.OpContext) (screen.Snapshot, error) {
		reads++
		if reads > 2 {
			<-rop.Ctx.Done()
			return screen.Snapshot{}, rop.Ctx.Err()
		}
		return screen.Snapshot{}, adb.NewFailure(adb.CodeADBError, "uiautomator dump 失败: could not get idle state.")
	}

	// 时限 1.3s、间隔 0.6s：第 3 轮在 1.2s 开场，只剩 0.1s 预算，读屏被切断
	res, err := locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 0, 1300*time.Millisecond, 600*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.rounds != 3 || !strings.Contains(res.fail.Message, "idle state") {
		t.Fatalf("rounds=%d message %q should keep the real read error", res.rounds, res.fail.Message)
	}
}

// 第一轮读屏就卡死到时限：没有任何真实原因可报，原因里说明是被时限切断的。
func TestLocateHungReadNamesTheDeadline(t *testing.T) {
	op, c, _ := newLoop(t)
	src := func(rop *adb.OpContext) (screen.Snapshot, error) {
		<-rop.Ctx.Done()
		return screen.Snapshot{}, rop.Ctx.Err()
	}

	res, err := locate(op, c.clock(), src, screen.MatchSpec{Text: "设置"}, 0, 20*time.Millisecond, 500*time.Millisecond)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if !strings.Contains(res.fail.Message, "拖到时限") {
		t.Fatalf("message %q should say the read ran into the deadline", res.fail.Message)
	}
}
