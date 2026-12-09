// Package screen 是 adb 读屏域：把 uiautomator dump 的无障碍树扁平化成去噪后的
// 元素摘要（文本/类型/坐标/可交互标记），并提供元素匹配与稳定性签名。扁平化、匹配、
// 签名都是无设备依赖的纯函数（CI 不需要真机）；采集见 collect.go，read-screen /
// find-elements 的 handler 接线见 register.go。
package screen

import (
	"fmt"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/uidump"
)

// Bounds 是元素的可见包围盒（已裁剪到视口）：左上角 (X,Y)、宽高 (W,H) 与中心 (CX,CY)。
// 中心是可见部分的中心——半露出的元素点得到、点得准。
type Bounds struct {
	X  int `json:"x"`
	Y  int `json:"y"`
	W  int `json:"w"`
	H  int `json:"h"`
	CX int `json:"cx"`
	CY int `json:"cy"`
}

// stateFlags 是进稳定性签名、但不进输出契约的节点状态位（焦点/勾选等变化也是界面变化）。
type stateFlags uint8

const (
	flagEnabled stateFlags = 1 << iota
	flagFocused
	flagChecked
	flagSelected
)

// ScreenElement 是扁平化后的一个可感知/可交互元素，字段名即契约（工作流与 AI 任务
// 按这些键读）：id 是 el_01 起的前序短编号；text 取 text、为空取 content-desc（去首尾
// 空白）；class_name 是 class 短名；editable 指 class 以 EditText 结尾。
type ScreenElement struct {
	ID         string  `json:"id"`
	Text       string  `json:"text,omitempty"`
	ResourceID string  `json:"resource_id,omitempty"`
	ClassName  string  `json:"class_name"`
	Bounds     Bounds  `json:"bounds"`
	Clickable  bool    `json:"clickable"`
	Editable   bool    `json:"editable"`
	Scrollable bool    `json:"scrollable"`
	Source     string  `json:"source"` // a11y | ocr | vision（本期只实现 a11y）
	Confidence float64 `json:"confidence"`

	flags stateFlags
}

// Interactive 报告元素是否可交互（可点 / 可输 / 可滚）。
func (el ScreenElement) Interactive() bool {
	return el.Clickable || el.Editable || el.Scrollable
}

// Filter 是读屏输出的收缩开关，只影响输出哪些元素，不影响节点本身的去噪规则。
type Filter struct {
	// ViewportOnly 再剔除部分露出视口的元素（只留完整可见的）。
	ViewportOnly bool
	// InteractiveOnly 只留可交互元素。
	InteractiveOnly bool
}

// MaxOutputElements 是单次输出（树块与 outputs.elements）的元素上限。车机整屏可达
// 数千可感知节点，全量输出既撑爆事件载荷也塞满 AI 上下文；内部匹配始终用全量列表。
const MaxOutputElements = 500

// Flatten 把无障碍树扁平化成去噪后的元素列表（前序遍历，即文档顺序）。
//
// 去噪规则：剔除包围盒非法/零宽高、visible-to-user=false、完全在视口外的节点；只保留
// 「有文本」或「可点/可输/可滚」的元素，装饰容器不输出；bounds 裁剪到视口，中心取可见
// 部分的中心。viewport 零尺寸表示视口未知：此时不裁剪、不按视口剔除。
// 编号在过滤后的列表上连续分配（el_01 起）。
func Flatten(tree *uidump.Tree, viewport adb.TreeBounds, f Filter) []ScreenElement {
	known := viewport.Width() > 0 && viewport.Height() > 0
	var out []ScreenElement
	var walk func(n *uidump.Node)
	walk = func(n *uidump.Node) {
		if el, ok := element(n, viewport, known, f); ok {
			out = append(out, el)
		}
		// 被剔除的容器其子节点照常逐个判定（可见性等属性每个节点自带）。
		for i := range n.Nodes {
			walk(&n.Nodes[i])
		}
	}
	walk(&tree.Node)
	for i := range out {
		out[i].ID = fmt.Sprintf("el_%02d", i+1)
	}
	return out
}

func element(n *uidump.Node, viewport adb.TreeBounds, known bool, f Filter) (ScreenElement, bool) {
	rect, ok := n.Rect()
	if !ok || rect.Width() <= 0 || rect.Height() <= 0 {
		return ScreenElement{}, false
	}
	if n.VisibleToUser != nil && !*n.VisibleToUser {
		return ScreenElement{}, false
	}
	partial := false
	if known {
		if clipped := intersect(rect, viewport); clipped != rect {
			if clipped.Width() <= 0 || clipped.Height() <= 0 {
				return ScreenElement{}, false // 完全在视口外
			}
			rect, partial = clipped, true
		}
	}

	el := ScreenElement{
		Text:       label(n),
		ResourceID: n.ResourceID,
		ClassName:  uidump.ShortClass(n.Class),
		Bounds:     boundsOf(rect),
		Clickable:  isTrue(n.Clickable),
		Editable:   strings.HasSuffix(n.Class, "EditText"),
		Scrollable: isTrue(n.Scrollable),
		Source:     "a11y",
		Confidence: 1,
		flags:      stateOf(n),
	}
	if el.Text == "" && !el.Interactive() {
		return ScreenElement{}, false // 装饰容器
	}
	if f.ViewportOnly && partial {
		return ScreenElement{}, false
	}
	if f.InteractiveOnly && !el.Interactive() {
		return ScreenElement{}, false
	}
	return el, true
}

// label 取元素文本：text 优先，为空取 content-desc，去首尾空白。
func label(n *uidump.Node) string {
	if text := strings.TrimSpace(n.Text); text != "" {
		return text
	}
	return strings.TrimSpace(n.ContentDesc)
}

func isTrue(v *bool) bool { return v != nil && *v }

func stateOf(n *uidump.Node) stateFlags {
	var s stateFlags
	if isTrue(n.Enabled) {
		s |= flagEnabled
	}
	if isTrue(n.Focused) {
		s |= flagFocused
	}
	if isTrue(n.Checked) {
		s |= flagChecked
	}
	if isTrue(n.Selected) {
		s |= flagSelected
	}
	return s
}

func intersect(a, b adb.TreeBounds) adb.TreeBounds {
	return adb.TreeBounds{
		Left:   max(a.Left, b.Left),
		Top:    max(a.Top, b.Top),
		Right:  min(a.Right, b.Right),
		Bottom: min(a.Bottom, b.Bottom),
	}
}

func boundsOf(r adb.TreeBounds) Bounds {
	return Bounds{X: r.Left, Y: r.Top, W: r.Width(), H: r.Height(), CX: r.Left + r.Width()/2, CY: r.Top + r.Height()/2}
}

// Limit 把输出截到 MaxOutputElements 以内：返回前 n 个元素与是否发生截断。
// 只截输出——调用方内部匹配仍应使用全量列表。
func Limit(els []ScreenElement) ([]ScreenElement, bool) {
	if len(els) <= MaxOutputElements {
		return els, false
	}
	return els[:MaxOutputElements], true
}
