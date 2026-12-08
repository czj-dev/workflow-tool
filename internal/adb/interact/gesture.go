package interact

import (
	"fmt"
	"strings"

	"workflow-tool/internal/adb"
)

// Swipe 是一次滑动的两个端点与时长（毫秒）。
type Swipe struct {
	X1, Y1     int
	X2, Y2     int
	DurationMS int
}

// 滚动方向是 DIRECTION 参数的取值，说的是「页面内容往哪边走」：down = 往下翻、看下面的
// 内容，手指向上滑。按内容方向命名是为了与用户的说法一致，省去每次心算手指方向。
const (
	DirDown  = "down"
	DirUp    = "up"
	DirLeft  = "left"
	DirRight = "right"
)

// DISTANCE_RATIO 是滚动行程占视口对应边长的比例：过小滑不动，过大起止点会落到状态栏 /
// 底部导航栏上，所以夹在这个范围里。
const (
	MinDistanceRatio     = 0.05
	MaxDistanceRatio     = 0.8
	DefaultDistanceRatio = 0.5
)

// 滑动的默认时长，以及滑动之后默认等界面安定的时长（毫秒）。
const (
	DefaultDurationMS = 300
	DefaultSettleMS   = 400
)

// ScrollVector 把「朝某个方向滚动」换算成视口内的一次滑动：行程 = ratio × 视口对应边长
// （ratio 夹到 [MinDistanceRatio, MaxDistanceRatio]），起止点关于视口中心对称、沿中线走，
// 所以任何比例都不会滑出视口。返回的滑动不带时长，调用方按 DURATION_MS 补。
// direction 不在四个方向内、或视口尺寸非正 → *adb.Failure{INVALID_PARAM}。
func ScrollVector(vp adb.TreeBounds, direction string, ratio float64) (Swipe, error) {
	dx, dy, err := scrollAxis(direction)
	if err != nil {
		return Swipe{}, err
	}
	if vp.Width() <= 0 || vp.Height() <= 0 {
		return Swipe{}, adb.NewFailure(adb.CodeInvalidParam, "视口尺寸非法（%dx%d），算不出滚动行程", vp.Width(), vp.Height())
	}

	edge := vp.Width()
	if dy != 0 {
		edge = vp.Height()
	}
	half := int(float64(edge)*min(max(ratio, MinDistanceRatio), MaxDistanceRatio)) / 2
	cx, cy := vp.Left+vp.Width()/2, vp.Top+vp.Height()/2
	return Swipe{X1: cx + dx*half, Y1: cy + dy*half, X2: cx - dx*half, Y2: cy - dy*half}, nil
}

// scrollAxis 把 DIRECTION 换算成 (dx, dy)：手指起点相对视口中心的方向，终点在另一侧。
// direction 不在四个方向内 → *adb.Failure{INVALID_PARAM}。单拆出来是为了 handler 能在
// 碰设备之前先验方向。
func scrollAxis(direction string) (dx, dy int, err error) {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case DirDown:
		dy = 1
	case DirUp:
		dy = -1
	case DirLeft:
		dx = -1
	case DirRight:
		dx = 1
	default:
		return 0, 0, adb.NewFailure(adb.CodeInvalidParam, "DIRECTION 必须是 %s / %s / %s / %s（页面内容往哪边走），实际为 %q",
			DirDown, DirUp, DirLeft, DirRight, direction)
	}
	return dx, dy, nil
}

// String 把滑动写成「x1,y1 → x2,y2」。
func (s Swipe) String() string {
	return fmt.Sprintf("%d,%d → %d,%d", s.X1, s.Y1, s.X2, s.Y2)
}
