package interact

import (
	"errors"
	"testing"

	"workflow-tool/internal/adb"
)

var fullHD = adb.TreeBounds{Right: 1920, Bottom: 1080}

// assertInvalid 断言 err 是「参数非法」（*adb.Failure，INVALID_PARAM）。
func assertInvalid(t *testing.T, err error) {
	t.Helper()
	var f *adb.Failure
	if !errors.As(err, &f) || f.Code != adb.CodeInvalidParam {
		t.Fatalf("want INVALID_PARAM failure, got %v", err)
	}
}

// 滚动方向说的是「页面内容往哪边走」，手指滑动方向与之相反：down（看下面的内容）是手指向上滑。
// 行程 = 占比 × 视口对应边长，起止点关于视口中心对称，端点永远落在视口内。
func TestScrollVector(t *testing.T) {
	cases := []struct {
		name  string
		vp    adb.TreeBounds
		dir   string
		ratio float64
		want  Swipe
	}{
		{"横屏向下：手指从 3/4 高滑到 1/4 高", fullHD, "down", 0.5, Swipe{X1: 960, Y1: 810, X2: 960, Y2: 270}},
		{"横屏向上：手指从 1/4 高滑到 3/4 高", fullHD, "up", 0.5, Swipe{X1: 960, Y1: 270, X2: 960, Y2: 810}},
		{"向右看内容：手指向左滑", fullHD, "right", 0.5, Swipe{X1: 1440, Y1: 540, X2: 480, Y2: 540}},
		{"向左看内容：手指向右滑", fullHD, "left", 0.5, Swipe{X1: 480, Y1: 540, X2: 1440, Y2: 540}},
		{"竖屏：纵向行程按屏幕高", adb.TreeBounds{Right: 1080, Bottom: 1920}, "down", 0.5, Swipe{X1: 540, Y1: 1440, X2: 540, Y2: 480}},
		{"横向行程按屏幕宽", fullHD, "left", 0.25, Swipe{X1: 720, Y1: 540, X2: 1200, Y2: 540}},
		{"视口带偏移（多屏）：沿这块屏的中线滑", adb.TreeBounds{Left: 100, Top: 50, Right: 1100, Bottom: 650}, "down", 0.5, Swipe{X1: 600, Y1: 500, X2: 600, Y2: 200}},
		{"占比过小夹到 0.05", fullHD, "down", 0, Swipe{X1: 960, Y1: 567, X2: 960, Y2: 513}},
		{"占比过大夹到 0.8", fullHD, "down", 2, Swipe{X1: 960, Y1: 972, X2: 960, Y2: 108}},
	}
	for _, c := range cases {
		got, err := ScrollVector(c.vp, c.dir, c.ratio)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}

	// 方向大小写不敏感、允许首尾空白
	if got, err := ScrollVector(fullHD, " Down ", 0.5); err != nil || got.Y1 != 810 {
		t.Errorf("case-insensitive direction: got %+v, %v", got, err)
	}
}

func TestScrollVectorRejectsBadInput(t *testing.T) {
	for _, dir := range []string{"", "sideways", "下"} {
		if _, err := ScrollVector(fullHD, dir, 0.5); err == nil {
			t.Errorf("direction %q should be rejected", dir)
		} else {
			assertInvalid(t, err)
		}
	}
	// 零尺寸视口算不出行程：报参数错误，而不是滑到 (0,0)
	_, err := ScrollVector(adb.TreeBounds{}, "down", 0.5)
	assertInvalid(t, err)
}
