package screen

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/adbtest"
	"workflow-tool/internal/adb/uidump"
)

var fullHD = adb.TreeBounds{Left: 0, Top: 0, Right: 1920, Bottom: 1080}

func mustFlatten(t *testing.T, xmlData string, viewport adb.TreeBounds, f Filter) []ScreenElement {
	t.Helper()
	tree, err := uidump.Parse(xmlData)
	if err != nil {
		t.Fatal(err)
	}
	return Flatten(tree, viewport, f)
}

// line 把元素压成一行可比对的摘要：id|text|resource-id|class|x,y,w,h|cx,cy|可点可输可滚。
func line(el ScreenElement) string {
	flag := func(on bool) byte {
		if on {
			return 'C'
		}
		return '-'
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d,%d,%d,%d|%d,%d|%c%c%c", el.ID, el.Text, el.ResourceID, el.ClassName,
		el.Bounds.X, el.Bounds.Y, el.Bounds.W, el.Bounds.H, el.Bounds.CX, el.Bounds.CY,
		flag(el.Clickable), flag(el.Editable), flag(el.Scrollable))
}

func lines(els []ScreenElement) []string {
	out := make([]string, len(els))
	for i, el := range els {
		out[i] = line(el)
	}
	return out
}

func TestFlattenDenoisesAndClips(t *testing.T) {
	got := lines(mustFlatten(t, adbtest.DumpFixture, fullHD, Filter{}))
	want := []string{
		// 文本去首尾空白；容器（无文本、不可交互）不输出
		"el_01|PHONELINK|com.baidu.che.codriver:id/title|TextView|40,60,560,100|320,110|---",
		"el_02|设置||Button|1600,60,280,100|1740,110|C--",
		// EditText 即便不可点也算可输；编号跳过被剔除的容器，前序连续
		"el_03||com.baidu.che.codriver:id/edit|EditText|40,200,1160,100|620,250|-C-",
		"el_04|||RecyclerView|0,320,1920,760|960,700|--C",
		"el_05|系统设置||TextView|40,340,560,100|320,390|---",
		// text 为空取 content-desc
		"el_06|返回||ImageButton|1700,340,160,160|1780,420|C--",
		// 部分露出视口：bounds 裁剪到视口，中心取可见部分的中心
		"el_07|半露出||TextView|1820,520,100,100|1870,570|---",
		"el_08|左侧半露||TextView|0,640,100,100|50,690|---",
		// 完全在视口外 / 零宽高 / visible-to-user=false 的节点已剔除
		"el_09|记住我||CheckBox|40,1020,360,50|220,1045|C--",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("elements:\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// 字段名即契约：工作流与 AI 任务按这些键读元素。
func TestScreenElementJSONContract(t *testing.T) {
	els := mustFlatten(t, adbtest.DumpFixture, fullHD, Filter{})
	data, err := json.Marshal(els[1])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"el_02","text":"设置","class_name":"Button","bounds":{"x":1600,"y":60,"w":280,"h":100,"cx":1740,"cy":110},"clickable":true,"editable":false,"scrollable":false,"source":"a11y","confidence":1}`
	if string(data) != want {
		t.Fatalf("json:\n got %s\nwant %s", data, want)
	}
}

func TestFlattenViewportOnlyDropsPartiallyVisible(t *testing.T) {
	els := mustFlatten(t, adbtest.DumpFixture, fullHD, Filter{ViewportOnly: true})
	var texts []string
	for _, el := range els {
		texts = append(texts, el.Text)
	}
	// 部分露出的「半露出」「左侧半露」被剔除（输入框与列表完整可见，保留），
	// 编号在过滤后的列表上连续
	if strings.Join(texts, ",") != "PHONELINK,设置,,,系统设置,返回,记住我" {
		t.Fatalf("texts = %v", texts)
	}
	for i, el := range els {
		if want := fmt.Sprintf("el_%02d", i+1); el.ID != want {
			t.Fatalf("ids not contiguous after filter: %v", ids(els))
		}
	}
}

func TestFlattenInteractiveOnlyKeepsActuators(t *testing.T) {
	els := mustFlatten(t, adbtest.DumpFixture, fullHD, Filter{InteractiveOnly: true})
	var texts []string
	for _, el := range els {
		texts = append(texts, el.Text)
	}
	// 只留可点/可输/可滚：纯文本节点不输出，输入框与列表保留
	if strings.Join(texts, ",") != "设置,,,返回,记住我" {
		t.Fatalf("texts = %v", texts)
	}
}

func TestFlattenUnknownViewportDoesNotClip(t *testing.T) {
	got := lines(mustFlatten(t, adbtest.DumpFixture, adb.TreeBounds{}, Filter{}))
	// 视口未知（零尺寸）：不裁剪、不按视口剔除，保留节点自身包围盒
	// 9 个常规元素 + 「屏外」
	if len(got) != 10 {
		t.Fatalf("want 10 elements (屏外 also kept), got %d:\n%s", len(got), strings.Join(got, "\n"))
	}
	if !strings.Contains(got[6], "|半露出||TextView|1820,520,200,100|1920,570|") {
		t.Fatalf("半露出 should keep its own bounds: %s", got[6])
	}
	if !strings.Contains(got[7], "|左侧半露||TextView|-100,640,200,100|0,690|") {
		t.Fatalf("左侧半露 should keep its own bounds: %s", got[7])
	}
}

func TestFlattenEmptyDump(t *testing.T) {
	if els := mustFlatten(t, `<hierarchy rotation="0"/>`, fullHD, Filter{}); len(els) != 0 {
		t.Fatalf("want no elements, got %v", lines(els))
	}
}

func ids(els []ScreenElement) []string {
	out := make([]string, len(els))
	for i, el := range els {
		out[i] = el.ID
	}
	return out
}

func TestLimitCapsOutput(t *testing.T) {
	makeEls := func(n int) []ScreenElement {
		els := make([]ScreenElement, n)
		for i := range els {
			els[i] = ScreenElement{ID: fmt.Sprintf("el_%03d", i+1), Text: "t"}
		}
		return els
	}
	all := makeEls(600)
	got, truncated := Limit(all)
	if !truncated || len(got) != 500 || got[499].ID != "el_500" || len(all) != 600 {
		t.Fatalf("truncated=%v len=%d last=%s (input must stay 600: %d)", truncated, len(got), got[len(got)-1].ID, len(all))
	}
	if got, truncated := Limit(makeEls(500)); truncated || len(got) != 500 {
		t.Fatalf("exactly at cap should not truncate: %v %d", truncated, len(got))
	}
	if got, truncated := Limit(makeEls(3)); truncated || len(got) != 3 {
		t.Fatalf("small list: %v %d", truncated, len(got))
	}
}
