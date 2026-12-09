package screen

import (
	"regexp"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/uidump"
)

// Snapshot 是一帧屏幕：视口尺寸、前台包名与去噪后的元素（全量，未按输出上限截断）。
type Snapshot struct {
	Width    int
	Height   int
	Package  string
	Viewport adb.TreeBounds
	Elements []ScreenElement
}

// Read 采集一帧屏幕元素：uiautomator dump → 解析 → 扁平化。视口取 dump 根节点的包围盒
// （多屏设备上就是应用所在那块屏），根节点不可用时回退 wm size。
// 失败返回 *adb.Failure（dump 失败 ADB_ERROR / 设备离线 DEVICE_OFFLINE）或 ctx 错误，
// 调用方经 OpContext.Result 收口。
func Read(op *adb.OpContext, f Filter) (Snapshot, error) {
	xmlData, err := uidump.Dump(op)
	if err != nil {
		return Snapshot{}, err
	}
	tree, err := uidump.Parse(xmlData)
	if err != nil {
		return Snapshot{}, adb.NewFailure(adb.CodeADBError, "解析 uiautomator dump 失败: %v", err)
	}
	root, ok := tree.Node.Rect()
	if !usable(root, ok) {
		if root, err = WMSize(op); err != nil {
			return Snapshot{}, err
		}
	}
	return Snapshot{
		Width: root.Width(), Height: root.Height(),
		Package:  packageOf(&tree.Node),
		Viewport: root,
		Elements: Flatten(tree, root, f),
	}, nil
}

// Viewport 返回手势可用的视口（scroll 按它换算行程）。尽力而为：uiautomator dump 成功
// 就用根节点包围盒；dump 失败（画面未静止、无障碍服务被占用）不算错，回退 wm size；
// 两路都拿不到才报错。ctx 结束（取消 / 超时）不回退，原样返回。
func Viewport(op *adb.OpContext) (adb.TreeBounds, error) {
	xmlData, err := uidump.Dump(op)
	if err != nil {
		if op.Ctx.Err() != nil {
			return adb.TreeBounds{}, err
		}
		return WMSize(op)
	}
	if tree, err := uidump.Parse(xmlData); err == nil {
		if root, ok := tree.Node.Rect(); usable(root, ok) {
			return root, nil
		}
	}
	return WMSize(op)
}

// usable 报告包围盒能否当视口：解析得出且宽高为正。
func usable(b adb.TreeBounds, ok bool) bool {
	return ok && b.Width() > 0 && b.Height() > 0
}

// packageOf 取前台包名：根节点的 package，根节点没有时取前序第一个带 package 的节点。
func packageOf(n *uidump.Node) string {
	if n.Package != "" {
		return n.Package
	}
	for i := range n.Nodes {
		if p := packageOf(&n.Nodes[i]); p != "" {
			return p
		}
	}
	return ""
}

var (
	overrideSizeRe = regexp.MustCompile(`(?m)^Override size:\s*(\d+)x(\d+)`)
	physicalSizeRe = regexp.MustCompile(`(?m)^Physical size:\s*(\d+)x(\d+)`)
)

// WMSize 读取默认显示屏的尺寸（`adb shell wm size`）。输出里 Override size 优先于
// Physical size：改过分辨率的设备实际按 Override 绘制。
func WMSize(op *adb.OpContext) (adb.TreeBounds, error) {
	res, err := adb.Run(op, "读取屏幕尺寸", "shell", "wm", "size")
	if err != nil {
		return adb.TreeBounds{}, err
	}
	width, height, ok := parseWMSize(res.Stdout + "\n" + res.Stderr)
	if !ok {
		return adb.TreeBounds{}, adb.NewFailure(adb.CodeADBError, "无法解析 wm size 输出: %s", strings.TrimSpace(res.Stdout))
	}
	return adb.TreeBounds{Right: width, Bottom: height}, nil
}

// parseWMSize 解析 `wm size` 的输出：Override size 优先于 Physical size，两者都没有
// 返回 ok=false。
func parseWMSize(out string) (width, height int, ok bool) {
	for _, re := range []*regexp.Regexp{overrideSizeRe, physicalSizeRe} {
		if m := re.FindStringSubmatch(out); m != nil {
			width, _ = strconv.Atoi(m[1])
			height, _ = strconv.Atoi(m[2])
			return width, height, true
		}
	}
	return 0, 0, false
}

// describe 概括一帧屏幕：尺寸与包名，如「1920x1080，com.baidu.che.codriver」。
func (s Snapshot) describe() string {
	if s.Package == "" {
		return strconv.Itoa(s.Width) + "x" + strconv.Itoa(s.Height)
	}
	return strconv.Itoa(s.Width) + "x" + strconv.Itoa(s.Height) + "，" + s.Package
}
