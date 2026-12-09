package screen

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/screencap"
)

func init() {
	adb.RegisterOperation("read-screen", handleReadScreen)
	adb.RegisterOperation("find-elements", handleFindElements)
}

// handleReadScreen 读一帧屏幕：元素写进 step outputs（code / elements / width / height …），
// 并渲染成一帧可搜索的树块。空 dump 也是成功：0 个元素，输出里注明。
// SCREENSHOT=true 时顺带截屏留档（路径写进 screenshot_path）；截到整屏纯色（受保护页面
// FLAG_SECURE / 熄屏）时降级为仅节点摘要并注明原因。
func handleReadScreen(op *adb.OpContext) adb.OpResult {
	snap, err := Read(op, Filter{
		ViewportOnly:    op.ParamBool("VIEWPORT_ONLY"),
		InteractiveOnly: op.ParamBool("INTERACTIVE_ONLY"),
	})
	if err != nil {
		return op.Result(err)
	}

	els, truncated := Limit(snap.Elements)
	message := "屏幕上没有可感知的元素（空 dump，" + snap.describe() + "）"
	if len(snap.Elements) > 0 {
		message = fmt.Sprintf("读到 %d 个元素", len(snap.Elements))
		if truncated {
			message += fmt.Sprintf("，仅输出前 %d 个", len(els))
		}
		message += "（" + snap.describe() + "）"
	}

	if len(snap.Elements) == 0 {
		op.EmitStdout(message)
	} else {
		name := snap.Package
		if name == "" {
			name = "屏幕"
		}
		op.EmitTree(Frame("屏幕元素", adb.TreeNode{
			Label: name, Kind: "screen",
			Detail: fmt.Sprintf("%dx%d · %d 个元素", snap.Width, snap.Height, len(snap.Elements)),
		}, snap.Elements))
	}

	// summary 是这一帧的摘要键；code / message 最后才并进去（截图失败时以失败原因为准）。
	summary := map[string]string{
		"width":         strconv.Itoa(snap.Width),
		"height":        strconv.Itoa(snap.Height),
		"package_name":  snap.Package,
		"element_count": strconv.Itoa(len(snap.Elements)),
		"truncated":     strconv.FormatBool(truncated),
		"elements":      MarshalElements(els),
	}
	var warned string // 截图降级时注明原因的那一行（stderr 也发这一行）
	if op.ParamBool("SCREENSHOT") {
		path, err := screencap.Save(op)
		switch {
		case err == nil:
			summary["screenshot_path"] = path
		case errors.Is(err, screencap.ErrSolid):
			// 屏幕读到了，只是这一帧截不下来：不算失败，降级为仅节点摘要，原因注明。
			warned = "截图未留存：" + err.Error()
			op.EmitStderr(warned)
			message += "；" + warned
		default:
			// 其余情况显式要的截图没拿到就是失败（SCREENSHOT_FAILED）：原因一行说清，已读到
			// 的元素摘要仍随 outputs 带出。用户取消 / 外部超时不带 code，沿用既有语义不并摘要。
			res := op.Result(err)
			if _, coded := res.Outputs["code"]; coded {
				for key, value := range summary {
					res.Outputs[key] = value
				}
			}
			return res
		}
	}
	summary["code"], summary["message"] = adb.CodeOK, message
	return adb.OpResult{ExitCode: 0, Stderr: warned, Outputs: summary}
}

// handleFindElements 读一帧并按条件匹配：命中则输出命中列表与目标（首个命中，或 INDEX
// 指定的那个）的可见中心；一个都没有 → TARGET_NOT_FOUND。
func handleFindElements(op *adb.OpContext) adb.OpResult {
	spec, index, err := findParams(op)
	if err != nil {
		return op.Result(err)
	}
	snap, err := Read(op, Filter{})
	if err != nil {
		return op.Result(err)
	}
	hits := Match(snap.Elements, spec)
	if len(hits) == 0 {
		res := adb.FailResult(op, adb.CodeTargetNotFound, fmt.Sprintf(
			"未找到匹配元素（%s）；屏幕上有 %d 个元素", spec, len(snap.Elements)))
		res.Outputs["matched_count"] = "0"
		res.Outputs["elements"] = "[]"
		return res
	}
	target, ok := At(hits, index)
	if !ok {
		return op.Result(adb.NewFailure(adb.CodeInvalidParam, "INDEX=%d 超出命中数（%d 个）", index, len(hits)))
	}

	els, truncated := Limit(hits)
	op.EmitTree(Frame(fmt.Sprintf("匹配元素 · %d 个", len(hits)), adb.TreeNode{
		Label: spec.String(), Kind: "match",
		Detail: fmt.Sprintf("目标 %s · 中心 %d,%d", target.ID, target.Bounds.CX, target.Bounds.CY),
	}, hits))

	return adb.OpResult{ExitCode: 0, Outputs: map[string]string{
		"code":          adb.CodeOK,
		"message":       fmt.Sprintf("匹配到 %d 个元素，目标 %s 中心 %d,%d", len(hits), target.ID, target.Bounds.CX, target.Bounds.CY),
		"matched_count": strconv.Itoa(len(hits)),
		"target_id":     target.ID,
		"target_text":   target.Text,
		"target_x":      strconv.Itoa(target.Bounds.CX),
		"target_y":      strconv.Itoa(target.Bounds.CY),
		"truncated":     strconv.FormatBool(truncated),
		"elements":      MarshalElements(els),
	}}
}

// findParams 解析 find-elements 的匹配条件与 INDEX（从 1 起，默认取首个命中）。
func findParams(op *adb.OpContext) (spec MatchSpec, index int, err error) {
	clickable, err := op.ParamTriBool("CLICKABLE")
	if err != nil {
		return spec, 0, err
	}
	editable, err := op.ParamTriBool("EDITABLE")
	if err != nil {
		return spec, 0, err
	}
	index, err = op.ParamInt("INDEX", 1, 1)
	if err != nil {
		return spec, 0, err
	}
	return MatchSpec{Text: op.ParamStr("TEXT"), Exact: op.ParamBool("EXACT"), Clickable: clickable, Editable: editable}, index, nil
}

// String 把匹配条件写成人可读的一段话，进失败原因与树块根节点。
func (s MatchSpec) String() string {
	want := strings.TrimSpace(s.Text)
	var parts []string
	switch {
	case want == "":
	case s.Exact:
		parts = append(parts, fmt.Sprintf("文本是「%s」", want))
	default:
		parts = append(parts, fmt.Sprintf("文本包含「%s」", want))
	}
	for _, flag := range []struct {
		want *bool
		name string
	}{{s.Clickable, "可点击"}, {s.Editable, "可输入"}} {
		if flag.want != nil {
			parts = append(parts, flag.name+"="+strconv.FormatBool(*flag.want))
		}
	}
	if len(parts) == 0 {
		return "任意元素"
	}
	return strings.Join(parts, "且")
}

// MarshalElements 把元素列表序列化成单行紧凑 JSON 数组（step outputs 的 elements 键），
// 供输出命中元素列表的 operation（find-elements / tap-text / 等待与滚动查找）共用。
// 元素只有基本类型字段，序列化不会失败。
func MarshalElements(els []ScreenElement) string {
	if len(els) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(els)
	return string(b)
}
