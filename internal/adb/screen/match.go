package screen

import (
	"hash/fnv"
	"strconv"
	"strings"
)

// MatchSpec 描述一次元素匹配，各条件之间是「且」。Text 为空表示不按文本过滤
// （如只要可输入框）；Clickable / Editable 为三态：nil = 不过滤，非 nil = 必须等于该值。
type MatchSpec struct {
	Text  string
	Exact bool // true = 去首尾空白后全等；false（默认）= 大小写敏感的包含
	// 「设置」默认也会命中「系统设置」——要精确命中再开 Exact。
	Clickable *bool
	Editable  *bool
}

// Match 返回符合条件的元素，保持原顺序。
func Match(els []ScreenElement, spec MatchSpec) []ScreenElement {
	want := strings.TrimSpace(spec.Text)
	out := make([]ScreenElement, 0, len(els))
	for _, el := range els {
		if want != "" && !textMatches(el.Text, want, spec.Exact) {
			continue
		}
		if spec.Clickable != nil && el.Clickable != *spec.Clickable {
			continue
		}
		if spec.Editable != nil && el.Editable != *spec.Editable {
			continue
		}
		out = append(out, el)
	}
	return out
}

func textMatches(elText, want string, exact bool) bool {
	if exact {
		return elText == want
	}
	return strings.Contains(elText, want)
}

// At 取列表里第 index 个元素（INDEX 从 1 起）；越界时 ok=false。
func At(els []ScreenElement, index int) (ScreenElement, bool) {
	if index < 1 || index > len(els) {
		return ScreenElement{}, false
	}
	return els[index-1], true
}

// Signature 返回元素集合的稳定性签名：对有序的 text|class|resource-id|bounds|flags
// 摘要做哈希。元素的内容、位置、状态位或顺序有任何变化，签名即不同；空集合返回 ""
// （空树不算稳定，调用方据空串区分）。
func Signature(els []ScreenElement) string {
	if len(els) == 0 {
		return ""
	}
	h := fnv.New64a()
	for _, el := range els {
		// 字符串带长度前缀：分隔符本身出现在文本里也不会让不同内容撞出同一串字节。
		field := func(s string) string { return strconv.Itoa(len(s)) + ":" + s }
		b := el.Bounds
		h.Write([]byte(field(el.Text) + "|" + field(el.ClassName) + "|" + field(el.ResourceID) +
			"|" + strconv.Itoa(b.X) + "," + strconv.Itoa(b.Y) + "," + strconv.Itoa(b.W) + "," + strconv.Itoa(b.H) +
			"|" + strconv.Itoa(signatureFlags(el)) + ";"))
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// signatureFlags 是进签名的状态位：可点/可输/可滚 + enabled/focused/checked/selected。
func signatureFlags(el ScreenElement) int {
	f := int(el.flags)
	if el.Clickable {
		f |= 1 << 7
	}
	if el.Editable {
		f |= 1 << 8
	}
	if el.Scrollable {
		f |= 1 << 9
	}
	return f
}
