package interact

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/foreground"
	"workflow-tool/internal/adb/screen"
)

// 等待类循环（等界面稳定 / 等应用到前台）的用例不碰 adb：时间由虚拟时钟驱动，观测是一段
// 按顺序回放的序列，断言第几轮停、哪个结果码、原因里说了什么。

// ---------- 夹具

// page 造一帧列表：texts 每项一行。
func page(texts ...string) observation {
	els := make([]screen.ScreenElement, len(texts))
	for i, text := range texts {
		els[i] = el(fmt.Sprintf("el_%02d", i+1), text, 960, 100+i*100)
	}
	return frame(els...)
}

// activityDump 是 dumpsys activity activities 的裁剪片段：comps 是各块屏的 topResumedActivity。
func activityDump(comps ...string) string {
	var b strings.Builder
	for _, comp := range comps {
		b.WriteString("  * Task{22c2e5 #8 type=standard A=10375:com.tinnove.launcher}\n")
		b.WriteString("    hist=#0\n")
		fmt.Fprintf(&b, "    topResumedActivity=ActivityRecord{868ec37 u0 %s t271}\n", comp)
	}
	return b.String()
}

// appObs 是脚本里的一次前台观测：各块屏的前台 Activity（tops），或一次失败。
type appObs struct {
	tops []foreground.ForegroundActivity
	err  error
}

// resumed 造一轮「各块屏的前台是 comps」的观测。
func resumed(comps ...string) appObs {
	return appObs{tops: foreground.ParseTopActivities(activityDump(comps...))}
}

func appFailed(msg string) appObs {
	return appObs{err: adb.NewFailure(adb.CodeADBError, "读取前台 Activity 失败: %s", msg)}
}

// appPlayback 按调用顺序回放一段前台观测序列；放完后重复最后一项。
func appPlayback(obs ...appObs) appSource {
	i := 0
	return func(*adb.OpContext) ([]foreground.ForegroundActivity, error) {
		o := obs[min(i, len(obs)-1)]
		i++
		return o.tops, o.err
	}
}

const (
	stableQuiet    = 800 * time.Millisecond
	stableInterval = 500 * time.Millisecond
)

// ---------- wait-stable

// 画面先变两次再静止：从第一次读到静止画面起、且至少两帧相同，满 QUIET_MS 才算稳定，
// 停在那一轮并带回那一帧。
func TestAwaitStableStopsOnceScreenHoldsStill(t *testing.T) {
	op, c, progress := newLoop(t)
	start := c.now
	still := frame(el("el_01", "设置", 1740, 110))
	src := playback(
		frame(el("el_01", "加载中", 960, 540)),
		frame(el("el_01", "设置", 1740, 110), el("el_02", "进度", 960, 540)),
		still, still, still, still)

	// 静止画面从第 3 轮（1s）起：第 5 轮（2s）才连续满 0.8s
	res, err := awaitStable(op, c.clock(), src, 5*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail != nil {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if res.rounds != 5 || c.now.Sub(start) != 2*time.Second {
		t.Fatalf("rounds=%d elapsed=%v, want 5 rounds at 2s", res.rounds, c.now.Sub(start))
	}
	if len(res.frame.Elements) != 1 || res.frame.Elements[0].Text != "设置" {
		t.Fatalf("should return the frame it settled on: %+v", res.frame.Elements)
	}
	// 每轮一行进度
	if len(*progress) != 4 {
		t.Fatalf("progress = %q", *progress)
	}
}

// 只读得到一帧就到点：没有第二帧佐证，不算稳定。
func TestAwaitStableNeedsTwoIdenticalFrames(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitStable(op, c.clock(), playback(frame(el("el_01", "设置", 1740, 110))),
		400*time.Millisecond, 100*time.Millisecond, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.rounds != 1 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
}

// 屏幕上没有可感知的元素（空树）说不清稳没稳定：一直空树 → TIMEOUT，原因说明是空树。
func TestAwaitStableNeverSettlesOnEmptyScreen(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitStable(op, c.clock(), playback(frame()), 2*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.rounds != 4 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
	for _, want := range []string{"空树", "2s", "4 轮"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
}

// 空树的那一轮说不清画面变没变：打断静默，之后重新数。
func TestAwaitStableEmptyFrameBreaksTheQuietStreak(t *testing.T) {
	op, c, _ := newLoop(t)
	still := frame(el("el_01", "设置", 1740, 110))

	// 0、0.5s 静止，1s 读到空树，1.5s 起又是静止画面：静默从 1.5s 数起，2.5s（第 6 轮）才满 0.8s
	res, err := awaitStable(op, c.clock(), playback(still, still, frame(), still, still, still),
		5*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 6 {
		t.Fatalf("err=%v fail=%+v rounds=%d, want 6", err, res.fail, res.rounds)
	}
}

// 读屏失败的那一轮同样说不清画面变没变：静默从下一次读成重新数。
func TestAwaitStableRestartsAfterUnreadableRound(t *testing.T) {
	op, c, progress := newLoop(t)
	still := frame(el("el_01", "设置", 1740, 110))

	// 0s 读到画面，0.5s 读失败，1s 起才重新读成：静默从 1s 数起，2s（第 5 轮）才满 0.8s
	res, err := awaitStable(op, c.clock(), playback(still, failed("could not get idle state"), still, still, still),
		5*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 5 {
		t.Fatalf("err=%v fail=%+v rounds=%d, want 5", err, res.fail, res.rounds)
	}
	// 失败的轮次也有进度行，用户看得到它在重试而不是卡死
	if len(*progress) != 4 || !strings.Contains((*progress)[1], "读屏失败") {
		t.Fatalf("progress = %q", *progress)
	}
}

// 到点画面还在变：TIMEOUT，原因说明界面一直在变。
func TestAwaitStableTimesOutWhileScreenKeepsChanging(t *testing.T) {
	op, c, _ := newLoop(t)
	n := 0
	src := func(*adb.OpContext) (screen.Snapshot, error) {
		n++
		return page(fmt.Sprintf("进度 %d%%", n)).snap, nil
	}

	res, err := awaitStable(op, c.clock(), src, 2*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.rounds != 4 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
	if !strings.Contains(res.fail.Message, "一直在变") {
		t.Errorf("message %q should say the screen kept changing", res.fail.Message)
	}
}

// 画面到点前才刚静止、没满静默期：不算稳定，原因说清差多少。
func TestAwaitStableTimesOutBeforeQuietPeriodElapses(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitStable(op, c.clock(), playback(page("设置")), time.Second, 5*time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if !strings.Contains(res.fail.Message, "没满 5s") {
		t.Errorf("message %q should say how long the screen had to hold still", res.fail.Message)
	}
}

// 到点前最后一轮只剩一点预算、被时限切断：那一轮什么都没看到，不算画面变了——原因照旧说
// 静止了多久、差多少，而不是「界面一直在变」。
func TestAwaitStableCutRoundIsNotAChange(t *testing.T) {
	op, c, _ := newLoop(t)
	still := frame(el("el_01", "设置", 1740, 110))
	reads := 0
	src := func(rop *adb.OpContext) (screen.Snapshot, error) {
		reads++
		if reads > 3 {
			<-rop.Ctx.Done()
			return screen.Snapshot{}, rop.Ctx.Err()
		}
		return still.snap, nil
	}

	// 0、0.5、1s 读到同一画面；第 4 轮在 1.5s 开场，只剩 0.1s 预算，读屏被切断
	res, err := awaitStable(op, c.clock(), src, 1600*time.Millisecond, 5*time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.rounds != 4 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
	for _, want := range []string{"只静止了 1.5s", "没满 5s"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
	if strings.Contains(res.fail.Message, "一直在变") {
		t.Errorf("message %q blames a change nobody saw: the cut round observed nothing", res.fail.Message)
	}
}

// 实测的静止时长截到 0.1s 再印：真机上一轮读屏带纳秒余数，原样印是「画面已连续
// 2.709092166s 未变」这样的噪声。
func TestAwaitStablePrintsMeasuredQuietToTenthOfSecond(t *testing.T) {
	op, c, progress := newLoop(t)
	still := frame(el("el_01", "设置", 1740, 110))
	// 每轮读屏耗 2.209s 零 92166ns：第 2 轮交卷时画面已静止 2.709092166s，差一点没满 2.8s
	reads := func(*adb.OpContext) (screen.Snapshot, error) {
		c.now = c.now.Add(2209*time.Millisecond + 92166*time.Nanosecond)
		return still.snap, nil
	}

	res, err := awaitStable(op, c.clock(), reads, 10*time.Second, 2800*time.Millisecond, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 3 {
		t.Fatalf("err=%v fail=%+v rounds=%d, want 3", err, res.fail, res.rounds)
	}
	if want := "等待界面稳定：画面已连续 2.7s 未变（要满 2.8s）"; len(*progress) != 2 || (*progress)[1] != want {
		t.Errorf("progress = %q, want %q", *progress, want)
	}
	// 结果里带的仍是实测值，怎么印留给 handler
	if want := 5418*time.Millisecond + 184332*time.Nanosecond; res.quiet != want {
		t.Errorf("quiet = %v, want the measured %v", res.quiet, want)
	}
}

// 只舍不入：画面静止了 2.790092166s，差一点没满 2.8s——四舍五入会印成「只静止了 2.8s，没满
// 2.8s」，自相矛盾。
func TestAwaitStableDoesNotRoundQuietUpToRequirement(t *testing.T) {
	op, c, _ := newLoop(t)
	still := frame(el("el_01", "设置", 1740, 110))
	read := 2290*time.Millisecond + 92166*time.Nanosecond
	reads := func(*adb.OpContext) (screen.Snapshot, error) {
		c.now = c.now.Add(read)
		return still.snap, nil
	}

	// 时限刚好够读完第 2 轮：到点原因说画面静止了多久、差多少
	res, err := awaitStable(op, c.clock(), reads, 2*read+stableInterval, 2800*time.Millisecond, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	for _, want := range []string{"只静止了 2.7s", "没满 2.8s"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
}

// 一轮都没读成：不是「等了很久没稳定」，是读屏本身坏了 → ADB_ERROR。
func TestAwaitStableAllReadsFailedIsADBError(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitStable(op, c.clock(), playback(failed("could not get idle state")), 2*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
}

// 设备离线后再等也不会好：立即以 DEVICE_OFFLINE 结束。
func TestAwaitStableStopsOnDeviceOffline(t *testing.T) {
	op, c, _ := newLoop(t)
	start := c.now
	offline := observation{err: adb.NewFailure(adb.CodeDeviceOffline, "error: device offline")}

	res, err := awaitStable(op, c.clock(), playback(offline), 5*time.Second, stableQuiet, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeDeviceOffline || res.rounds != 1 || c.now != start {
		t.Fatalf("err=%v fail=%+v rounds=%d elapsed=%v", err, res.fail, res.rounds, c.now.Sub(start))
	}
}

// ---------- wait-for-app

// 目标应用第 3 轮才到前台：前两轮干等，到了即结束并带回那个 Activity。
func TestAwaitAppStopsWhenPackageReachesForeground(t *testing.T) {
	op, c, progress := newLoop(t)
	start := c.now
	launcher := "com.tinnove.launcher/.WallpaperActivity"
	src := appPlayback(resumed(launcher), resumed(launcher), resumed("com.baidu.che.codriver/.DebugActivity"))

	res, err := awaitApp(op, c.clock(), src, "com.baidu.che.codriver", 20*time.Second, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 3 || c.now.Sub(start) != time.Second {
		t.Fatalf("err=%v fail=%+v rounds=%d elapsed=%v", err, res.fail, res.rounds, c.now.Sub(start))
	}
	if res.activity.Component != "com.baidu.che.codriver/.DebugActivity" {
		t.Fatalf("activity = %+v", res.activity)
	}
	// 前两轮各一行进度，点名当时的前台
	if len(*progress) != 2 || !strings.Contains((*progress)[1], launcher) {
		t.Fatalf("progress = %q", *progress)
	}
}

// 多屏车机每块屏各有一个前台 Activity：任何一块屏上是目标包就算到了。
func TestAwaitAppMatchesAnyDisplay(t *testing.T) {
	op, c, _ := newLoop(t)
	src := appPlayback(resumed("com.tinnove.launcher/.WallpaperActivity", "com.baidu.che.codriver/.DebugActivity"))

	res, err := awaitApp(op, c.clock(), src, "com.baidu.che.codriver", 20*time.Second, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 1 || res.activity.ShortName != "DebugActivity" {
		t.Fatalf("err=%v fail=%+v rounds=%d activity=%+v", err, res.fail, res.rounds, res.activity)
	}
}

// 到点目标还没来：TIMEOUT，原因点名最后一轮的前台应用，方便看出是卡在哪个应用里。
func TestAwaitAppTimesOutNamingForegroundApps(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitApp(op, c.clock(), appPlayback(resumed("com.tinnove.launcher/.WallpaperActivity")),
		"com.baidu.che.codriver", 3*time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout || res.rounds != 6 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
	for _, want := range []string{"等待 com.baidu.che.codriver 到前台超时", "3s", "6 轮", "com.tinnove.launcher/.WallpaperActivity"} {
		if !strings.Contains(res.fail.Message, want) {
			t.Errorf("message %q should mention %q", res.fail.Message, want)
		}
	}
}

// 一直解析不到前台 Activity（无前台应用，或系统版本低于 Android 10）：TIMEOUT，原因说明这一点。
func TestAwaitAppTimesOutWithoutAnyForegroundActivity(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitApp(op, c.clock(), appPlayback(resumed()), "com.baidu.che.codriver", time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeTimeout {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
	if !strings.Contains(res.fail.Message, "没解析到前台 Activity") {
		t.Errorf("message %q should say no foreground activity was ever parsed", res.fail.Message)
	}
}

// 读失败不是结论：接着等。
func TestAwaitAppToleratesReadFailures(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitApp(op, c.clock(), appPlayback(appFailed("dumpsys 失败"), appFailed("dumpsys 失败"),
		resumed("com.baidu.che.codriver/.DebugActivity")), "com.baidu.che.codriver", 20*time.Second, stableInterval)
	if err != nil || res.fail != nil || res.rounds != 3 {
		t.Fatalf("err=%v fail=%+v rounds=%d", err, res.fail, res.rounds)
	}
}

// 一轮都没读成：读前台这件事本身坏了 → ADB_ERROR。
func TestAwaitAppAllReadsFailedIsADBError(t *testing.T) {
	op, c, _ := newLoop(t)

	res, err := awaitApp(op, c.clock(), appPlayback(appFailed("dumpsys 失败")), "com.baidu.che.codriver", time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeADBError {
		t.Fatalf("err=%v fail=%+v", err, res.fail)
	}
}

// 设备离线：立即以 DEVICE_OFFLINE 结束，不再轮询。
func TestAwaitAppStopsOnDeviceOffline(t *testing.T) {
	op, c, _ := newLoop(t)
	start := c.now
	offline := appObs{err: adb.NewFailure(adb.CodeDeviceOffline, "error: device offline")}

	res, err := awaitApp(op, c.clock(), appPlayback(offline), "com.baidu.che.codriver", 20*time.Second, stableInterval)
	if err != nil || res.fail == nil || res.fail.Code != adb.CodeDeviceOffline || res.rounds != 1 || c.now != start {
		t.Fatalf("err=%v fail=%+v rounds=%d elapsed=%v", err, res.fail, res.rounds, c.now.Sub(start))
	}
}
