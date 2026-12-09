package interact

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screen"
)

// swipeRecorder 记下滚动查找发出的每一次滑动。
type swipeRecorder struct{ swipes []Swipe }

func (r *swipeRecorder) do(s Swipe) error {
	r.swipes = append(r.swipes, s)
	return nil
}

// findTarget 是滚动查找用例的常用配置：向下滚、最多 3 次、滑完等 400ms 再读屏。
func findTarget(text string) scrollConfig {
	return scrollConfig{direction: DirDown, text: text, maxSwipes: 3, ratio: DefaultDistanceRatio,
		durationMS: DefaultDurationMS, wait: 400 * time.Millisecond}
}

// changingPages 每次读屏给一屏不同的内容（画面一直在变）。
func changingPages() source {
	n := 0
	return func(*adb.OpContext) (screen.Snapshot, error) {
		n++
		return page(fmt.Sprintf("第 %d 屏", n)).snap, nil
	}
}

// 目标翻两屏才出现：每滑一次读一屏，读到目标即停，带回它的坐标。
func TestScrollUntilStopsAtTarget(t *testing.T) {
	op, c, progress := newLoop(t)
	start := c.now
	target := el("el_02", "目标", 320, 390)
	src := playback(page("条目 1", "条目 2", "条目 3"), page("条目 4", "条目 5"),
		frame(el("el_01", "条目 7", 960, 100), target))
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), src, findTarget("目标"), rec.do)
	if err != nil || res.fail != nil || res.swipes != 2 || res.target != target {
		t.Fatalf("err=%v fail=%+v swipes=%d target=%+v", err, res.fail, res.swipes, res.target)
	}
	// 每滑一次等 400ms 再读屏
	if len(rec.swipes) != 2 || c.now.Sub(start) != 800*time.Millisecond {
		t.Fatalf("swipes=%v elapsed=%v, want 2 swipes 800ms apart", rec.swipes, c.now.Sub(start))
	}
	// 每滑一次一行进度
	if len(*progress) != 2 {
		t.Fatalf("progress = %q", *progress)
	}
}

// 第一帧就有目标：不用滑。
func TestScrollUntilDoesNotSwipeWhenTargetAlreadyVisible(t *testing.T) {
	op, c, _ := newLoop(t)
	target := el("el_01", "目标", 320, 390)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), playback(frame(target)), findTarget("目标"), rec.do)
	if err != nil || res.fail != nil || res.swipes != 0 || res.target != target || len(rec.swipes) != 0 {
		t.Fatalf("err=%v fail=%+v swipes=%d target=%+v sent=%v", err, res.fail, res.swipes, res.target, rec.swipes)
	}
}

// 滑满上限仍没找到：TIMEOUT，原因带上滑了几次、找的是什么。
func TestScrollUntilTimesOutAfterMaxSwipes(t *testing.T) {
	op, c, _ := newLoop(t)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), changingPages(), findTarget("目标"), rec.do)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.swipes != 3 || len(rec.swipes) != 3 {
		t.Fatalf("err=%v fail=%+v swipes=%d sent=%v", err, res.fail, res.swipes, rec.swipes)
	}
	for _, want := range []string{"「目标」", "3 次"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
	// 最后一帧留着（失败时带出元素摘要）
	if len(res.last.Elements) != 1 || res.last.Elements[0].Text != "第 4 屏" {
		t.Fatalf("last frame should be kept: %+v", res.last.Elements)
	}
}

// 滑动手势本身失败（input swipe 报错）：原样上抛，不再滑。
func TestScrollUntilPropagatesSwipeFailure(t *testing.T) {
	op, c, _ := newLoop(t)
	injected := adb.NewFailure(adb.CodeADBError, "滑动 失败（exit 1）: Injecting to another application requires INJECT_EVENTS")

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1")), findTarget("目标"),
		func(Swipe) error { return injected })
	if !errors.Is(err, injected) || res.swipes != 0 {
		t.Fatalf("err=%v swipes=%d", err, res.swipes)
	}
}

// ---------- 找边缘

// 不给 TARGET_TEXT 是找边缘：滑到画面不再变化为止。
func TestScrollUntilEdgeModeStopsWhenScreenStopsChanging(t *testing.T) {
	op, c, _ := newLoop(t)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1", "条目 2"), page("条目 3"), page("条目 3")), findTarget(""), rec.do)
	if err != nil || res.fail != nil || res.swipes != 2 || !res.edge || len(rec.swipes) != 2 {
		t.Fatalf("err=%v fail=%+v swipes=%d edge=%v sent=%v", err, res.fail, res.swipes, res.edge, rec.swipes)
	}
	if res.target.ID != "" {
		t.Errorf("edge mode has no target element, got %+v", res.target)
	}
}

// 已经在边缘：滑一次画面没变就收手。
func TestScrollUntilEdgeModeStopsAfterOneSwipeAtTheEdge(t *testing.T) {
	op, c, _ := newLoop(t)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1"), page("条目 1")), findTarget(""), rec.do)
	if err != nil || res.fail != nil || res.swipes != 1 || !res.edge {
		t.Fatalf("err=%v fail=%+v swipes=%d edge=%v", err, res.fail, res.swipes, res.edge)
	}
}

// 滑到头那一屏可能是空的（只剩装饰容器）：空树之间同样按「画面没变」处理。
func TestScrollUntilEdgeModeTreatsEmptyFramesAsUnchanged(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := scrollUntil(op, c.clock(), playback(frame(), frame()), findTarget(""), (&swipeRecorder{}).do)
	if err != nil || res.fail != nil || res.swipes != 1 || !res.edge {
		t.Fatalf("err=%v fail=%+v swipes=%d edge=%v", err, res.fail, res.swipes, res.edge)
	}
}

// 一直在变：滑满上限 → TIMEOUT，原因说没到边。
func TestScrollUntilEdgeModeTimesOut(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := scrollUntil(op, c.clock(), changingPages(), findTarget(""), (&swipeRecorder{}).do)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.swipes != 3 {
		t.Fatalf("err=%v fail=%+v swipes=%d", err, res.fail, res.swipes)
	}
	if !strings.Contains(res.fail.Message, "没到边") {
		t.Errorf("message %q should say the edge was never reached", res.fail.Message)
	}
}

// ---------- 读屏失败

// 读屏失败的那一轮不滑（看不清画面就滑是盲滑）：等一会儿重读。
func TestScrollUntilRetriesReadWithoutSwiping(t *testing.T) {
	op, c, _ := newLoop(t)
	target := el("el_01", "目标", 320, 390)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1"), failed("could not get idle state"), frame(target)),
		findTarget("目标"), rec.do)
	if err != nil || res.fail != nil || res.swipes != 1 || res.target != target || len(rec.swipes) != 1 {
		t.Fatalf("err=%v fail=%+v swipes=%d target=%+v sent=%v", err, res.fail, res.swipes, res.target, rec.swipes)
	}
}

// 连续 3 轮读不成：读屏本身坏了 → ADB_ERROR，带上最后一次原因与已滑次数。
func TestScrollUntilGivesUpAfterThreeFailedReads(t *testing.T) {
	op, c, _ := newLoop(t)
	rec := &swipeRecorder{}

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1"), failed("could not get idle state")), findTarget("目标"), rec.do)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError || res.swipes != 1 || len(rec.swipes) != 1 {
		t.Fatalf("err=%v fail=%+v swipes=%d sent=%v", err, res.fail, res.swipes, rec.swipes)
	}
	for _, want := range []string{"连续 3 轮读屏失败", "idle state", "已滑 1 次"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
}

// 失败不累计：中间读成过就重新数。
func TestScrollUntilDoesNotAccumulateUnrelatedReadFailures(t *testing.T) {
	op, c, _ := newLoop(t)
	target := el("el_01", "目标", 320, 390)
	src := playback(page("条目 1"), failed("busy"), failed("busy"), page("条目 5"), failed("busy"), failed("busy"), frame(target))

	res, err := scrollUntil(op, c.clock(), src, findTarget("目标"), (&swipeRecorder{}).do)
	if err != nil || res.fail != nil || res.swipes != 2 || res.target != target {
		t.Fatalf("err=%v fail=%+v swipes=%d target=%+v", err, res.fail, res.swipes, res.target)
	}
}

// 设备离线：立即以 DEVICE_OFFLINE 结束，不再滑。
func TestScrollUntilStopsOnDeviceOffline(t *testing.T) {
	op, c, _ := newLoop(t)
	rec := &swipeRecorder{}
	offline := observation{err: adb.NewFailure(adb.CodeDeviceOffline, "error: device offline")}

	res, err := scrollUntil(op, c.clock(), playback(page("条目 1"), offline), findTarget("目标"), rec.do)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeDeviceOffline || res.swipes != 1 || len(rec.swipes) != 1 {
		t.Fatalf("err=%v fail=%+v swipes=%d sent=%v", err, res.fail, res.swipes, rec.swipes)
	}
}

// 用户点「停止」：滑完后的等待里立刻以 ctx 错误结束，不产生结论。
func TestScrollUntilStopsWhenCancelled(t *testing.T) {
	op, c, _ := newLoop(t)
	ctx, cancel := context.WithCancel(context.Background())
	op.Ctx = ctx
	cancelled := c.clock()
	cancelled.wait = func(time.Duration) error { cancel(); return ctx.Err() }

	res, err := scrollUntil(op, cancelled, playback(page("条目 1")), findTarget("目标"), (&swipeRecorder{}).do)
	if !errors.Is(err, context.Canceled) || res.fail != nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
}

// 滑动按 DIRECTION 与比例、从这一帧的视口换算：向上滚是手指下滑（起点在视口上半），
// 时长取 DURATION_MS。
func TestScrollUntilSwipesAlongDirectionWithinViewport(t *testing.T) {
	op, c, _ := newLoop(t)
	first := page("条目 1")
	first.snap.Viewport = adb.TreeBounds{Left: 100, Top: 50, Right: 1100, Bottom: 650}
	cfg := findTarget("")
	cfg.direction = DirUp
	rec := &swipeRecorder{}

	if _, err := scrollUntil(op, c.clock(), playback(first, first), cfg, rec.do); err != nil {
		t.Fatal(err)
	}
	want := Swipe{X1: 600, Y1: 200, X2: 600, Y2: 500, DurationMS: 300}
	if len(rec.swipes) != 1 || rec.swipes[0] != want {
		t.Fatalf("swipes = %+v, want %+v", rec.swipes, want)
	}
}
