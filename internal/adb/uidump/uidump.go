// Package uidump 是 uiautomator dump 的采集与解析：前台信息（View 树）与读屏共用
// 同一份，不各留一套。解析是纯函数（Parse / ParseBounds），采集见 collect.go。
package uidump

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
)

// Node 是 uiautomator dump 的一个节点（无障碍树，非字面 View 树——用于定位可交互控件）。
type Node struct {
	Class         string `xml:"class,attr"`
	Text          string `xml:"text,attr"`
	ContentDesc   string `xml:"content-desc,attr"`
	ResourceID    string `xml:"resource-id,attr"`
	Package       string `xml:"package,attr"`
	Index         string `xml:"index,attr"`
	DrawingOrder  string `xml:"drawing-order,attr"`
	Bounds        string `xml:"bounds,attr"`
	Clickable     *bool  `xml:"clickable,attr"`
	Enabled       *bool  `xml:"enabled,attr"`
	Focusable     *bool  `xml:"focusable,attr"`
	Focused       *bool  `xml:"focused,attr"`
	Selected      *bool  `xml:"selected,attr"`
	Checked       *bool  `xml:"checked,attr"`
	Scrollable    *bool  `xml:"scrollable,attr"`
	VisibleToUser *bool  `xml:"visible-to-user,attr"`
	Nodes         []Node `xml:"node"`
}

// Tree 是 uiautomator dump XML 的根。XMLName 强校验根元素是 hierarchy，
// 非 hierarchy 输出（错误信息）会 Unmarshal 失败。
type Tree struct {
	XMLName  xml.Name `xml:"hierarchy"`
	Rotation string   `xml:"rotation,attr"`
	Node     Node     `xml:"node"`
}

// Parse 解析 uiautomator dump 的 XML。
func Parse(data string) (*Tree, error) {
	var t Tree
	if err := xml.Unmarshal([]byte(data), &t); err != nil {
		return nil, err
	}
	return &t, nil
}

var boundsRe = regexp.MustCompile(`^\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]$`)

// ParseBounds 解析节点包围盒 `[left,top][right,bottom]`（像素，右下开区间）。
// 格式不符返回 ok=false。
func ParseBounds(raw string) (adb.TreeBounds, bool) {
	m := boundsRe.FindStringSubmatch(raw)
	if m == nil {
		return adb.TreeBounds{}, false
	}
	values := make([]int, 4)
	for i := range values {
		value, err := strconv.Atoi(m[i+1])
		if err != nil {
			return adb.TreeBounds{}, false
		}
		values[i] = value
	}
	return adb.TreeBounds{Left: values[0], Top: values[1], Right: values[2], Bottom: values[3]}, true
}

// Rect 返回节点包围盒；Bounds 属性缺失或非法时 ok=false（调用方丢弃该节点）。
func (n *Node) Rect() (adb.TreeBounds, bool) {
	return ParseBounds(n.Bounds)
}

// ShortClass 取 class 短名：android.widget.TextView → TextView（无点原样）。无障碍树的
// class 恒为全限定名（几乎都是 android.widget.* 前缀），短名足够区分且省列宽：前台信息的
// View 树拿它作 kind 与匿名节点标签兜底，读屏拿它作 class_name。
func ShortClass(class string) string {
	if i := strings.LastIndex(class, "."); i >= 0 {
		return class[i+1:]
	}
	return class
}
