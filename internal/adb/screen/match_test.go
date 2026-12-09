package screen

import (
	"strings"
	"testing"

	"workflow-tool/internal/adb/adbtest"
)

func fixtureElements(t *testing.T) []ScreenElement {
	t.Helper()
	return mustFlatten(t, adbtest.DumpFixture, fullHD, Filter{})
}

func matchTexts(t *testing.T, els []ScreenElement, spec MatchSpec) string {
	t.Helper()
	matches := Match(els, spec)
	texts := make([]string, len(matches))
	for i, el := range matches {
		texts[i] = el.Text
	}
	return strings.Join(texts, ",")
}

func boolPtr(v bool) *bool { return &v }

func TestMatchContainsIsCaseSensitive(t *testing.T) {
	els := fixtureElements(t)
	// 默认是包含匹配：「设置」同时命中「设置」与「系统设置」
	if got := matchTexts(t, els, MatchSpec{Text: "设置"}); got != "设置,系统设置" {
		t.Fatalf("contains: %q", got)
	}
	if got := matchTexts(t, els, MatchSpec{Text: "phonelink"}); got != "" {
		t.Fatalf("must be case-sensitive, got %q", got)
	}
	if got := matchTexts(t, els, MatchSpec{Text: " PHONELINK "}); got != "PHONELINK" {
		t.Fatalf("spec text should be trimmed, got %q", got)
	}
	// 匹配的是元素的 text 字段：text 为空的元素取 content-desc
	if got := matchTexts(t, els, MatchSpec{Text: "返回"}); got != "返回" {
		t.Fatalf("content-desc: %q", got)
	}
}

func TestMatchExact(t *testing.T) {
	els := fixtureElements(t)
	if got := matchTexts(t, els, MatchSpec{Text: "设置", Exact: true}); got != "设置" {
		t.Fatalf("exact: %q", got)
	}
	if got := matchTexts(t, els, MatchSpec{Text: " 系统设置 ", Exact: true}); got != "系统设置" {
		t.Fatalf("exact (trimmed): %q", got)
	}
}

func TestMatchFlagFilters(t *testing.T) {
	els := fixtureElements(t)
	// 文本为空 = 不按文本过滤，只看标记
	if got := matchTexts(t, els, MatchSpec{Clickable: boolPtr(true)}); got != "设置,返回,记住我" {
		t.Fatalf("clickable: %q", got)
	}
	matches := Match(els, MatchSpec{Editable: boolPtr(true)})
	if len(matches) != 1 || matches[0].ClassName != "EditText" {
		t.Fatalf("editable: %v", lines(matches))
	}
	// false 也是过滤条件：只要不可点的
	if got := matchTexts(t, els, MatchSpec{Text: "设", Clickable: boolPtr(false)}); got != "系统设置" {
		t.Fatalf("clickable=false: %q", got)
	}
	// 文本与标记可组合
	if got := matchTexts(t, els, MatchSpec{Text: "设置", Clickable: boolPtr(true)}); got != "设置" {
		t.Fatalf("text+clickable: %q", got)
	}
	// 互相矛盾的条件 → 无命中
	if got := matchTexts(t, els, MatchSpec{Clickable: boolPtr(true), Editable: boolPtr(true)}); got != "" {
		t.Fatalf("contradiction: %q", got)
	}
}

func TestMatchEmptySpecKeepsOrder(t *testing.T) {
	els := fixtureElements(t)
	if got := Match(els, MatchSpec{}); len(got) != len(els) {
		t.Fatalf("empty spec should match all, got %d of %d", len(got), len(els))
	}
	if len(Match(nil, MatchSpec{Text: "设置"})) != 0 {
		t.Fatal("nil input should give no matches")
	}
}

func TestAtIsOneBased(t *testing.T) {
	els := fixtureElements(t)
	matches := Match(els, MatchSpec{Text: "设置"})
	if len(matches) != 2 {
		t.Fatalf("matches = %v", lines(matches))
	}
	if el, ok := At(matches, 2); !ok || el.Text != "系统设置" {
		t.Fatalf("At(2) = %v, %v", el, ok)
	}
	for _, index := range []int{0, 3, -1} {
		if _, ok := At(matches, index); ok {
			t.Fatalf("At(%d) should be out of range", index)
		}
	}
}

func TestSignatureChangesWithContent(t *testing.T) {
	els := fixtureElements(t)
	base := Signature(els)
	if base == "" {
		t.Fatal("non-empty list must have a signature")
	}
	if Signature(els) != base || Signature(fixtureElements(t)) != base {
		t.Fatal("same content must give the same signature")
	}
	if Signature(nil) != "" || Signature([]ScreenElement{}) != "" {
		t.Fatal("empty list has no signature (empty tree never counts as stable)")
	}

	// 顺序、文本、位置、状态位任一变化都是「界面变了」
	reordered := append([]ScreenElement{}, els...)
	reordered[0], reordered[1] = reordered[1], reordered[0]
	if Signature(reordered) == base {
		t.Fatal("order change must change the signature")
	}
	retexted := append([]ScreenElement{}, els...)
	retexted[0].Text += "!"
	if Signature(retexted) == base {
		t.Fatal("text change must change the signature")
	}
	moved := append([]ScreenElement{}, els...)
	moved[0].Bounds.X++
	if Signature(moved) == base {
		t.Fatal("bounds change must change the signature")
	}

	// 勾选状态变化（不在输出契约里，但属于界面变化）
	unchecked := mustFlatten(t, strings.Replace(adbtest.DumpFixture, `checked="true"`, `checked="false"`, 1), fullHD, Filter{})
	if Signature(unchecked) == base {
		t.Fatal("checked-state change must change the signature")
	}
}
