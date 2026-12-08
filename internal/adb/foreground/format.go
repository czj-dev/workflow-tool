package foreground

import (
	"fmt"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/uidump"
)

// sectionWidth 是段落标题分隔线总显示宽度。
const sectionWidth = 50

// displayWidth 按等宽终端惯例估算显示宽度：CJK 等宽字符算 2 列，其余 1 列。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r >= 0x1100 && (r <= 0x115f || // Hangul Jamo
			r >= 0x2e80 && r <= 0xa4cf || // CJK 部首~Yi
			r >= 0xac00 && r <= 0xd7a3 || // Hangul 音节
			r >= 0xf900 && r <= 0xfaff || // CJK 兼容表意
			r >= 0xfe30 && r <= 0xfe4f || // CJK 兼容形式
			r >= 0xff00 && r <= 0xff60 || // 全角形式
			r >= 0xffe0 && r <= 0xffe6 ||
			r >= 0x20000 && r <= 0x3fffd) { // CJK 扩展
			w += 2
		} else {
			w++
		}
	}
	return w
}

// padDisplay 右侧补空格到目标显示宽度。
func padDisplay(s string, width int) string {
	if d := width - displayWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// sectionTitle 生成 `── name ──────` 分隔线（总宽 sectionWidth）。
func sectionTitle(name string) string {
	head := "── " + name + " "
	return head + strings.Repeat("─", max(2, sectionWidth-displayWidth(head)))
}

// formatActivity 输出前台 Activity 段。
func formatActivity(a ForegroundActivity) []string {
	kv := func(key, value string) string {
		return "  " + padDisplay(key, 6) + value
	}
	return []string{
		sectionTitle("前台 Activity"),
		kv("组件", a.Component),
		kv("短名", a.ShortName),
		kv("包名", a.Package),
		kv("Task", "#"+a.TaskID),
	}
}

// windowKeyShort 把超长 dumpsys 键名映射为短展示名（排版友好）。
var windowKeyShort = map[string]string{
	"mTopFullscreenOpaqueWindowState": "mTopFullscreenOpaqueWindow",
}

// formatWindows 输出焦点窗口段：每 display 一个 [Display N] 小节。
// ID 为空的 fallback 块标题为 [default]。
func formatWindows(ws []WindowDisplay) []string {
	lines := []string{sectionTitle("焦点窗口")}
	for _, w := range ws {
		title := w.ID
		if title == "" {
			title = "default"
		}
		lines = append(lines, "  [Display "+title+"]")
		for _, f := range w.Focus {
			key := windowKeyShort[f.Key]
			if key == "" {
				key = f.Key
			}
			lines = append(lines, "    "+padDisplay(key, 27)+f.Value)
		}
	}
	return lines
}

func addStringProperty(properties map[string]any, key, value string) {
	if value != "" {
		properties[key] = value
	}
}

func addNumberProperty(properties map[string]any, key, raw string) {
	if raw == "" {
		return
	}
	if value, err := strconv.Atoi(raw); err == nil {
		properties[key] = value
	}
}

func addBoolProperty(properties map[string]any, key string, value *bool) {
	if value != nil {
		properties[key] = *value
	}
}

func uiProperties(n *uidump.Node) map[string]any {
	properties := make(map[string]any)
	addStringProperty(properties, "class", n.Class)
	addStringProperty(properties, "text", n.Text)
	addStringProperty(properties, "content-desc", n.ContentDesc)
	addStringProperty(properties, "resource-id", n.ResourceID)
	addStringProperty(properties, "package", n.Package)
	addNumberProperty(properties, "index", n.Index)
	addNumberProperty(properties, "drawing-order", n.DrawingOrder)
	if bounds, ok := uidump.ParseBounds(n.Bounds); ok {
		properties["bounds"] = bounds
	}
	addBoolProperty(properties, "clickable", n.Clickable)
	addBoolProperty(properties, "enabled", n.Enabled)
	addBoolProperty(properties, "focusable", n.Focusable)
	addBoolProperty(properties, "focused", n.Focused)
	addBoolProperty(properties, "selected", n.Selected)
	addBoolProperty(properties, "checked", n.Checked)
	addBoolProperty(properties, "scrollable", n.Scrollable)
	addBoolProperty(properties, "visible-to-user", n.VisibleToUser)
	return properties
}

// uiTreeNode 把 uidump.Node 转为树协议节点。properties 是通用只读属性对象，
// 不改变现有树行的 kind、label、detail 和 children 语义。
func uiTreeNode(n *uidump.Node) adb.TreeNode {
	short := uidump.ShortClass(n.Class)
	tn := adb.TreeNode{Kind: short, Label: short, Properties: uiProperties(n)}
	var parts []string
	switch {
	case n.Text != "":
		tn.Label = strconv.Quote(truncateDisplay(n.Text, 40))
		if n.ResourceID != "" {
			parts = append(parts, "id="+n.ResourceID)
		}
	case n.ContentDesc != "":
		tn.Label = n.ContentDesc
	case n.ResourceID != "":
		tn.Label = n.ResourceID
	}
	if n.Clickable != nil && *n.Clickable {
		parts = append(parts, "clickable")
	}
	if n.Bounds != "" {
		parts = append(parts, n.Bounds)
	}
	tn.Detail = strings.Join(parts, " · ")
	if len(n.Nodes) > 0 {
		tn.Children = make([]adb.TreeNode, 0, len(n.Nodes))
		for i := range n.Nodes {
			tn.Children = append(tn.Children, uiTreeNode(&n.Nodes[i]))
		}
	}
	return tn
}

// emitUITree 发射 View 树段：小节标题文本行 + 一帧树（"tree" 流，前端原地
// 渲染可交互树块——替代原 formatTree 缩进文本树，深度折叠由前端接管）。
// 硬护栏：总节点数超 adb.MaxTreeNodes 时深度优先截断，警告进树块 title 与 … 节点。
func emitUITree(op *adb.OpContext, t *uidump.Tree) {
	root := uiTreeNode(&t.Node)
	total := adb.CountTreeNodes([]adb.TreeNode{root})
	title := fmt.Sprintf("uiautomator · 共 %d 节点", total)
	nodes := []adb.TreeNode{root}
	if total > adb.MaxTreeNodes {
		nodes, _ = adb.TruncateNodes(nodes, adb.MaxTreeNodes)
		title += fmt.Sprintf(" · 超上限已截断 %d", total-adb.MaxTreeNodes)
	}
	op.EmitStdout(sectionTitle("View 树"))
	op.EmitTree(adb.TreeFrame{Title: title, Nodes: nodes, DefaultExpandAll: true})
}

// truncateDisplay 按显示宽度截断（返回串显示宽度 ≤ width+省略号），超出时以 "…" 结尾。
func truncateDisplay(s string, width int) string {
	w := 0
	for i, r := range s {
		rw := displayWidth(string(r))
		if w+rw > width {
			return s[:i] + "…"
		}
		w += rw
	}
	return s
}
