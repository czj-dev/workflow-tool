package uidump

import (
	"testing"

	"workflow-tool/internal/adb"
)

// fixture 裁剪自真机 uiautomator dump 产物（保留属性结构，删减层数）。
const treeFixture = `<?xml version='1.0' encoding='UTF-8' standalone='yes' ?>
<hierarchy rotation="0">
  <node index="0" text="" resource-id="com.tinnove.aiassistant:id/root_view" class="android.widget.FrameLayout" package="com.tinnove.aiassistant" content-desc="" clickable="false" bounds="[932,180][1984,1228]">
    <node text="" resource-id="com.tinnove.aiassistant:id/ai_cui_card_container" class="android.widget.FrameLayout" clickable="false" bounds="[932,180][1984,1228]">
      <node text="登录" resource-id="com.example.app:id/login" class="android.widget.Button" clickable="true" bounds="[100,800][300,880]"/>
    </node>
  </node>
</hierarchy>`

func TestParse(t *testing.T) {
	tree, err := Parse(treeFixture)
	if err != nil {
		t.Fatal(err)
	}
	root := tree.Node
	if root.Class != "android.widget.FrameLayout" || root.ResourceID != "com.tinnove.aiassistant:id/root_view" {
		t.Fatalf("root = %+v", root)
	}
	if root.Bounds != "[932,180][1984,1228]" {
		t.Fatalf("bounds = %q", root.Bounds)
	}
	if len(root.Nodes) != 1 || len(root.Nodes[0].Nodes) != 1 {
		t.Fatalf("unexpected nesting: %+v", root)
	}
	btn := root.Nodes[0].Nodes[0]
	if btn.Text != "登录" || btn.Clickable == nil || !*btn.Clickable || btn.Class != "android.widget.Button" {
		t.Fatalf("button = %+v", btn)
	}
	if tree.Rotation != "0" {
		t.Fatalf("rotation = %q", tree.Rotation)
	}
}

func TestParseAttributes(t *testing.T) {
	data := `<hierarchy><node index="0" class="android.widget.Button" package="com.example" content-desc="菜单" drawing-order="2" clickable="false" enabled="false" focusable="true" focused="false" selected="true" checked="false" scrollable="true" visible-to-user="false" bounds="[1,2][30,40]"/></hierarchy>`
	tree, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	n := tree.Node
	if n.Index != "0" || n.Package != "com.example" || n.ContentDesc != "菜单" || n.DrawingOrder != "2" {
		t.Fatalf("string attributes = %+v", n)
	}
	for name, got := range map[string]*bool{
		"clickable":       n.Clickable,
		"enabled":         n.Enabled,
		"focusable":       n.Focusable,
		"focused":         n.Focused,
		"selected":        n.Selected,
		"checked":         n.Checked,
		"scrollable":      n.Scrollable,
		"visible-to-user": n.VisibleToUser,
	} {
		if got == nil {
			t.Fatalf("%s missing", name)
		}
	}
	if *n.Clickable || *n.Enabled || !*n.Focusable || *n.Focused || !*n.Selected || *n.Checked || !*n.Scrollable || *n.VisibleToUser {
		t.Fatalf("boolean attributes = %+v", n)
	}
}

// 非 hierarchy 的输出（错误信息等）必须解析失败，而不是得到一棵空树。
func TestParseInvalid(t *testing.T) {
	if _, err := Parse("not xml at all"); err == nil {
		t.Fatal("expected error for invalid xml")
	}
	if _, err := Parse("<?xml version='1.0'?><other/>"); err == nil {
		t.Fatal("expected error for missing hierarchy root") // xml: 期望 hierarchy 元素
	}
}

// XML 实体还原成原文：读屏按文本匹配，`&amp;` 这类转义不能留在文本里。
func TestParseUnescapesEntities(t *testing.T) {
	tree, err := Parse(`<hierarchy><node text="A &amp; B &lt;c&gt;" package="p" bounds="[0,0][10,10]"/></hierarchy>`)
	if err != nil {
		t.Fatal(err)
	}
	if got := tree.Node.Text; got != `A & B <c>` {
		t.Fatalf("text = %q", got)
	}
}

func TestParseBounds(t *testing.T) {
	cases := []struct {
		raw  string
		want adb.TreeBounds
		ok   bool
	}{
		{"[100,800][300,880]", adb.TreeBounds{Left: 100, Top: 800, Right: 300, Bottom: 880}, true},
		{"[0,-380][1080,-300]", adb.TreeBounds{Left: 0, Top: -380, Right: 1080, Bottom: -300}, true},
		{"[-8,-8][92,92]", adb.TreeBounds{Left: -8, Top: -8, Right: 92, Bottom: 92}, true},
		{"", adb.TreeBounds{}, false},
		{"invalid", adb.TreeBounds{}, false},
		{"[0,0]", adb.TreeBounds{}, false},
		{"[0,0][10]", adb.TreeBounds{}, false},
		{"[0,0][10,20][1,1]", adb.TreeBounds{}, false},
		{"[0, 0][10, 20]", adb.TreeBounds{}, false},
		{"[a,b][c,d]", adb.TreeBounds{}, false},
	}
	for _, c := range cases {
		got, ok := ParseBounds(c.raw)
		if ok != c.ok || got != c.want {
			t.Errorf("ParseBounds(%q) = %+v, %v; want %+v, %v", c.raw, got, ok, c.want, c.ok)
		}
	}
}

// Node.Rect 取不到或非法时 ok=false，调用方据此丢弃该节点。
func TestNodeRect(t *testing.T) {
	n := &Node{Bounds: "[932,180][1984,1228]"}
	b, ok := n.Rect()
	if !ok || b != (adb.TreeBounds{Left: 932, Top: 180, Right: 1984, Bottom: 1228}) {
		t.Fatalf("Bounds = %+v, %v", b, ok)
	}
	if _, ok := (&Node{}).Rect(); ok {
		t.Fatal("空 bounds 应 ok=false")
	}
}

func TestShortClass(t *testing.T) {
	if ShortClass("android.widget.TextView") != "TextView" {
		t.Fatal("qualified class")
	}
	if ShortClass("Button") != "Button" {
		t.Fatal("plain class")
	}
}
