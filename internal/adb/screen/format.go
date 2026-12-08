package screen

import (
	"fmt"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
)

// Frame 渲染一帧元素树块：title 进块头，root 汇总屏幕/匹配条件，els 是它的扁平子节点
// （文档顺序，全部展开）。只渲染前 MaxOutputElements 个，超出时末尾追加截断标记节点，
// 注明还有多少个没输出。
func Frame(title string, root adb.TreeNode, els []ScreenElement) adb.TreeFrame {
	shown, truncated := Limit(els)
	children := make([]adb.TreeNode, 0, len(shown)+1)
	for _, el := range shown {
		children = append(children, node(el))
	}
	if truncated {
		children = append(children, adb.TreeNode{
			Label:  "…",
			Detail: fmt.Sprintf("输出截断：另有 %d 个元素未列出（上限 %d），可用条件缩小范围", len(els)-len(shown), MaxOutputElements),
		})
	}
	root.Children = children
	return adb.TreeFrame{Title: title, Nodes: []adb.TreeNode{root}, DefaultExpandAll: true}
}

// node 把一个元素渲染成树节点：Label 是可读名（文本加引号，其次 resource-id，最后
// class 短名），Kind 是 class 短名（类型徽标），Detail 是「编号 · 标记 · 可见中心 ·
// 可见包围盒」，Path 是可见中心坐标——点叶子即复制，可直接粘进点击类动作的 X / Y。
func node(el ScreenElement) adb.TreeNode {
	label := el.ClassName
	switch {
	case el.Text != "":
		label = strconv.Quote(strings.Join(strings.Fields(el.Text), " "))
	case el.ResourceID != "":
		label = el.ResourceID
	}
	return adb.TreeNode{
		Label: label, Kind: el.ClassName,
		Detail: detail(el),
		Path:   strconv.Itoa(el.Bounds.CX) + "," + strconv.Itoa(el.Bounds.CY),
	}
}

func detail(el ScreenElement) string {
	parts := []string{el.ID}
	for _, flag := range []struct {
		on   bool
		name string
	}{{el.Clickable, "clickable"}, {el.Editable, "editable"}, {el.Scrollable, "scrollable"}} {
		if flag.on {
			parts = append(parts, flag.name)
		}
	}
	b := el.Bounds
	return fmt.Sprintf("%s · 中心 %d,%d · [%d,%d][%d,%d]", strings.Join(parts, " · "),
		b.CX, b.CY, b.X, b.Y, b.X+b.W, b.Y+b.H)
}
