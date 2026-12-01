package registry

import (
	"fmt"
	"strings"
	"unicode"
)

const SubagentModelKey = "SUBAGENT_MODEL"

// NormalizeSubagentModel 校验可选模型引用并去掉两端的空白。
func NormalizeSubagentModel(raw string) (string, error) {
	model := strings.TrimSpace(raw)
	if model == "" {
		return "", nil
	}
	if strings.ContainsFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", fmt.Errorf("%s 必须是模型 ID 或 provider/ID，且不能包含空白或控制字符", SubagentModelKey)
	}
	for _, part := range strings.Split(model, "/") {
		if part == "" {
			return "", fmt.Errorf("%s 的模型引用不能包含空路径段", SubagentModelKey)
		}
	}
	return model, nil
}
