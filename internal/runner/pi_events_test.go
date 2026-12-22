package runner

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// feedLines 依次喂入若干行（emit 传 nil，只收集不推送）。
func feedLines(p *piEventParser, lines ...string) {
	for _, l := range lines {
		p.feed(l, nil)
	}
}

// 真实事件流回放（阶段 0 用真实端点录制：/tmp/pi-spike/raw.jsonl 迁移而来）。
// 覆盖 session 头、user 回显（块数组形态）、thinking/text 增量与 end 权威块、
// message_end 收口、usage 逐帧刷新（中途 0 帧不能覆盖真实值）。
func TestPiEventParserRealStreamFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/pi_stream.jsonl")
	if err != nil {
		t.Fatalf("读 fixture: %v", err)
	}
	var aiText, aiThink, aiTool []string
	emit := func(stream, line string) {
		switch stream {
		case "ai":
			aiText = append(aiText, line)
		case "ai-thinking":
			aiThink = append(aiThink, line)
		case "ai-tool":
			aiTool = append(aiTool, line)
		default:
			t.Errorf("意外的流类型 %q: %q", stream, line)
		}
	}
	p := newPiEventParser()
	for _, ln := range strings.Split(string(raw), "\n") {
		p.feed(ln, emit)
	}

	outputs := map[string]string{}
	p.writeOutputs(outputs)
	if outputs["session_id"] != "01a21c1f-8456-7696-b1e9-36b0f88eeb77" {
		t.Errorf("session_id = %q", outputs["session_id"])
	}
	// usage 取 message_end 收口的权威值，不是中途的 0 帧
	if outputs["input_tokens"] != "1298" || outputs["output_tokens"] != "36" {
		t.Errorf("分项 tokens = %q / %q", outputs["input_tokens"], outputs["output_tokens"])
	}
	if outputs["total_tokens"] != "1334" {
		t.Errorf("total_tokens = %q", outputs["total_tokens"])
	}
	if outputs["cost_usd"] != "0" {
		t.Errorf("cost_usd = %q（网关不回价是常态，应为 0）", outputs["cost_usd"])
	}

	// 终值：text 为权威块「收到」；thinking 为完整思考块
	if got := p.text(); got != "收到" {
		t.Errorf("text = %q", got)
	}
	if got := p.thinking(); !strings.Contains(got, `My previous reply was "收到"`) {
		t.Errorf("thinking 应为完整块，got %q", got)
	}

	// 流式 emit：增量原样推送
	if got := strings.Join(aiText, ""); got != "收到" {
		t.Errorf("ai 增量拼接 = %q", got)
	}
	if got := strings.Join(aiThink, ""); !strings.Contains(got, "The user is asking") {
		t.Errorf("ai-thinking 增量拼接异常: %q", got)
	}
	if len(aiTool) != 0 {
		t.Errorf("本流无工具调用，却 emit 了 %d 条 ai-tool", len(aiTool))
	}
	if msg, bad := p.streamError(); bad {
		t.Errorf("不应有流内错误: %q", msg)
	}
}

func TestPiEventParserEndReplacesDeltas(t *testing.T) {
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"草稿"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":1,"content":"定稿"}}`,
	)
	if got := p.text(); got != "定稿" {
		t.Fatalf("*_end 权威值应替换 delta 累计，got %q", got)
	}
}

func TestPiEventParserRunTextAcrossMessages(t *testing.T) {
	// 两条 assistant 消息（模拟工具调用回合）：text 跨消息拼接；
	// 第二条只写 contentIndex 0，不能残留第一条的块（thinking idx0 + text idx1）
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"想"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"A"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"想"},{"type":"text","text":"A"}],"stopReason":"stop"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"B"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"B"}],"stopReason":"stop"}}`,
	)
	if got := p.text(); got != "AB" {
		t.Fatalf("run 级拼接 = %q，应为 AB（且不残留上一条的块）", got)
	}
	if got := p.thinking(); got != "想" {
		t.Fatalf("thinking = %q", got)
	}
}

func TestPiEventParserUnsettledKeepsPartialText(t *testing.T) {
	// 流中断（无 message_end）：半截增量计入最终 text，不丢
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"已收口"}],"stopReason":"stop"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"半截"}}`,
	)
	if got := p.text(); got != "已收口半截" {
		t.Fatalf("流中断不应丢半截增量，got %q", got)
	}
}

func TestPiEventParserSkipsNonAssistantAndStart(t *testing.T) {
	p := newPiEventParser()
	var emitted []string
	emit := func(stream, line string) { emitted = append(emitted, stream) }
	// 阶段 0 实测：system/user 的 content 可能是纯字符串；message_start 是占位
	// （assistant 的 start 也带 stopReason=pending 与 0 帧 usage，不能当真）
	p.feed(`{"type":"message_start","message":{"role":"user","content":"用户原文"}}`, emit)
	p.feed(`{"type":"message_end","message":{"role":"user","content":"用户原文"}}`, emit)
	p.feed(`{"type":"message_start","message":{"role":"assistant","content":[{"type":"text","text":"占位"}],"stopReason":"pending","usage":{"input":0,"output":0,"totalTokens":0,"cost":{"total":0}}}}`, emit)
	if got := p.text(); got != "" {
		t.Errorf("非 assistant 消息 / message_start 不参与重组，got %q", got)
	}
	if _, bad := p.streamError(); bad {
		t.Error("不应误判失败（pending 不是 error）")
	}
	if len(emitted) != 0 {
		t.Errorf("不应有 emit，got %v", emitted)
	}
	outputs := map[string]string{}
	p.writeOutputs(outputs)
	if _, ok := outputs["total_tokens"]; ok {
		t.Error("message_start 的 usage 不应写入 outputs")
	}
	p.writeOutputs(nil) // nil 容器不炸
}

func TestPiEventParserStreamErrorFromStopReason(t *testing.T) {
	// 阶段 0 实测：错误模型 id → pi exit 0 + stopReason=error + errorMessage 透传
	p := newPiEventParser()
	feedLines(p, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"503: {\"message\":\"当前分组 default 下对于模型 GLM-5.3-Flash-内部[1m] 无可用渠道\",\"type\":\"one_api_error\"}"}}`)
	msg, bad := p.streamError()
	if !bad {
		t.Fatal("stopReason=error 应判流内失败")
	}
	if !strings.Contains(msg, "无可用渠道") {
		t.Fatalf("errorMessage 应透传，got %q", msg)
	}
}

func TestPiEventParserStreamErrorFallbackText(t *testing.T) {
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"报错前的半截"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"报错前的半截"}],"stopReason":"error"}}`,
	)
	if msg, _ := p.streamError(); msg != "报错前的半截" {
		t.Fatalf("无 errorMessage 时退回消息文本，got %q", msg)
	}
}

func TestPiEventParserStreamErrorGenericFallback(t *testing.T) {
	p := newPiEventParser()
	feedLines(p, `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"aborted"}}`)
	if msg, _ := p.streamError(); msg != "assistant message aborted" {
		t.Fatalf("文本与 errorMessage 皆空时的兜底文案，got %q", msg)
	}
}

func TestPiEventParserAborted(t *testing.T) {
	p := newPiEventParser()
	feedLines(p, `{"type":"agent_settled","aborted":false}`)
	if _, bad := p.streamError(); bad {
		t.Fatal("aborted=false 不算失败")
	}

	p2 := newPiEventParser()
	feedLines(p2,
		`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"先行错误"}}`,
		`{"type":"agent_settled","aborted":true}`,
	)
	if msg, _ := p2.streamError(); msg != "先行错误" {
		t.Fatalf("message_end 的错误优先，agent_settled 不覆盖，got %q", msg)
	}

	p3 := newPiEventParser()
	feedLines(p3, `{"type":"agent_settled","aborted":true}`)
	if msg, bad := p3.streamError(); !bad || msg != "agent aborted" {
		t.Fatalf("中止兜底，got (%q,%v)", msg, bad)
	}
}

// piText / piThinking 是 assistant content 的单个块，供 piEndLine 拼 message_end。
func piText(s string) map[string]string {
	return map[string]string{"type": "text", "text": s}
}

func piThinking(s string) map[string]string {
	return map[string]string{"type": "thinking", "thinking": s}
}

// piEndLine 拼 assistant 的 message_end 事件：content 为 blocks（空即空块数组），errMsg
// 非空时带 errorMessage。
func piEndLine(stop, errMsg string, blocks ...map[string]string) string {
	content := "[]"
	if len(blocks) > 0 {
		raw, err := json.Marshal(blocks)
		if err != nil {
			panic(err)
		}
		content = string(raw)
	}
	msg := map[string]any{"role": "assistant", "content": json.RawMessage(content), "stopReason": stop}
	if errMsg != "" {
		msg["errorMessage"] = errMsg
	}
	return piEventLine("message_end", map[string]any{"message": msg})
}

// piRetryLine 拼 pi 内置自动重试的 auto_retry_start 事件。
func piRetryLine(attempt, maxAttempts, delayMs int, errMsg string) string {
	return piEventLine("auto_retry_start", map[string]any{
		"attempt": attempt, "maxAttempts": maxAttempts, "delayMs": delayMs, "errorMessage": errMsg,
	})
}

func piEventLine(typ string, fields map[string]any) string {
	fields["type"] = typ
	b, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestPiEventParserStreamErrorClearedByLaterNormalMessage(t *testing.T) {
	// pi 内置自动重试：模型请求出错 → message_end(error) → auto_retry_start → 重发的
	// 消息正常收口。成败看最后一条 assistant 消息：中途那次 error 不算失败，那次失败
	// 尝试的半截文本也不进最终输出。
	for _, recovered := range []string{"stop", "toolUse"} {
		t.Run(recovered, func(t *testing.T) {
			p := newPiEventParser()
			feedLines(p,
				piEndLine("toolUse", "", piText("先读文件"), piThinking("想读")),
				piEndLine("error", "Connection error.: ECONNRESET", piText("半截"), piThinking("半截思考")),
				piRetryLine(1, 3, 2000, "Connection error.: ECONNRESET"),
				piEndLine(recovered, "", piText("巡检已完成")),
				`{"type":"agent_settled","aborted":false}`,
			)
			if msg, bad := p.streamError(); bad {
				t.Fatalf("瞬时错误已被重试接住，不应判流内失败: %q", msg)
			}
			if got := p.text(); got != "先读文件巡检已完成" {
				t.Fatalf("text = %q，应不含失败那次尝试的半截文本", got)
			}
			if got := p.thinking(); got != "想读" {
				t.Fatalf("thinking = %q，应不含失败那次尝试的思考", got)
			}
		})
	}
}

func TestPiEventParserStreamErrorSticksWhenRetriesExhausted(t *testing.T) {
	// 重试次数用尽：最后一条 assistant 消息仍是 error → 判失败，文案取最后一条；
	// 运行以失败收场时，各次失败尝试的文本照旧进最终输出（不丢）。
	p := newPiEventParser()
	feedLines(p,
		piEndLine("error", "第一次出错", piText("半截一")),
		piRetryLine(1, 3, 2000, "第一次出错"),
		piEndLine("error", "最后一次出错", piText("半截二")),
		`{"type":"auto_retry_end","success":false,"attempt":1,"finalError":"最后一次出错"}`,
	)
	msg, bad := p.streamError()
	if !bad || msg != "最后一次出错" {
		t.Fatalf("重试用尽应判失败并取最后一条文案，got (%q, %v)", msg, bad)
	}
	if got := p.text(); got != "半截一半截二" {
		t.Fatalf("失败收场时失败尝试的文本不应丢，got %q", got)
	}
}

func TestPiEventParserAbortedAfterRecoveryStillFails(t *testing.T) {
	// error 被接住之后 agent 仍然中止（agent_settled.aborted）：中止照旧判失败。
	p := newPiEventParser()
	feedLines(p,
		piEndLine("error", "瞬时错误"),
		piEndLine("stop", "", piText("答")),
		`{"type":"agent_settled","aborted":true}`,
	)
	if msg, bad := p.streamError(); !bad || msg != "agent aborted" {
		t.Fatalf("agent 中止应判失败，got (%q, %v)", msg, bad)
	}
}

func TestPiEventParserRetryHint(t *testing.T) {
	// auto_retry_start 推一行 stderr 提示，让瞬时错误当场可见；成败判定不看它。
	var got []string
	emit := func(stream, line string) { got = append(got, stream+":"+line) }
	p := newPiEventParser()
	p.feed(piRetryLine(1, 3, 2000, "Connection error.: ECONNRESET\n详情第二行"), emit)
	p.feed(piRetryLine(2, 3, 4000, strings.Repeat("长", 300)), emit)
	p.feed(`{"type":"auto_retry_end","success":true,"attempt":2}`, emit)
	want := []string{
		"stderr:[retry] 模型请求出错，pi 自动重试 1/3（2s 后）：Connection error.: ECONNRESET",
		"stderr:[retry] 模型请求出错，pi 自动重试 2/3（4s 后）：" + strings.Repeat("长", 200) + "…",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("提示行 =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, bad := p.streamError(); bad {
		t.Fatal("提示不参与成败判定")
	}

	// 出错前已经吐了半截文本：增量早就流到前端了，提示里明说那半截不算数
	got = nil
	p = newPiEventParser()
	feedLines(p, piEndLine("error", "Connection error.", piText("半截")))
	p.feed(piRetryLine(2, 3, 4000, "Connection error."), emit)
	want = []string{"stderr:[retry] 模型请求出错，pi 自动重试 2/3（4s 后）：Connection error.；出错前已输出的半截内容不计入结果"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("有半截文本时的提示行 = %q，want %q", got, want)
	}
}

func TestPiEventParserToolEvents(t *testing.T) {
	var tools []string
	emit := func(stream, line string) {
		if stream != "ai-tool" {
			t.Errorf("应为 ai-tool 流，got %q", stream)
			return
		}
		tools = append(tools, line)
	}
	p := newPiEventParser()
	feedWithEmit := func(l string) { p.feed(l, emit) }
	feedWithEmit(`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_end","contentIndex":0,"toolCall":{"id":"call_1","name":"Read","arguments":{"file_path":"package.json"}}}}`)
	feedWithEmit(`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_end","contentIndex":1,"toolCall":{"id":"call_2","name":"Bash","arguments":{}}}}`)
	const subagentContent = `[{"type":"text","text":"子代理失败"},{"type":"text","text":"部分结果"}]`
	feedWithEmit(`{"type":"tool_execution_end","toolCallId":"call_1","isError":true,"result":{"content":` + subagentContent + `}}`)
	feedWithEmit(`{"type":"tool_execution_end","toolCallId":"call_2","result":{"content":"boom","isError":true}}`)
	feedWithEmit(`{"type":"tool_execution_end","toolCallId":"call_3","isError":false,"result":{"content":"ok","isError":true}}`)
	// 无 id 的调用与结果跳过（防配对悬挂）
	feedWithEmit(`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_end","toolCall":{"name":"NoID"}}}`)
	feedWithEmit(`{"type":"tool_execution_end","result":{"content":"x"}}`)

	if len(tools) != 5 {
		t.Fatalf("应 emit 5 条 ai-tool，got %d: %v", len(tools), tools)
	}
	var call struct {
		ID    string            `json:"id"`
		Name  string            `json:"name"`
		Input map[string]string `json:"input"`
	}
	if err := json.Unmarshal([]byte(tools[0]), &call); err != nil {
		t.Fatalf("tool_use payload 不是合法 JSON: %v", err)
	}
	if call.ID != "call_1" || call.Name != "Read" || call.Input["file_path"] != "package.json" {
		t.Errorf("tool_use 字段: %+v", call)
	}
	var call2 struct {
		ID    string            `json:"id"`
		Name  string            `json:"name"`
		Input map[string]string `json:"input"`
	}
	if err := json.Unmarshal([]byte(tools[1]), &call2); err != nil {
		t.Fatalf("tool_use payload 不是合法 JSON: %v", err)
	}
	if call2.ID != "call_2" || call2.Name != "Bash" || len(call2.Input) != 0 {
		t.Errorf("空 arguments 应透传 {}，got %+v", call2)
	}
	for i, want := range []struct {
		id      string
		content string
		isError bool
	}{
		{"call_1", subagentContent, true},
		{"call_2", `"boom"`, true},
		{"call_3", `"ok"`, false}, // 顶层 false 覆盖嵌套 true。
	} {
		var got struct {
			ID      string          `json:"id"`
			Content json.RawMessage `json:"content"`
			IsError *bool           `json:"isError"`
		}
		payload := tools[2+i]
		if err := json.Unmarshal([]byte(payload), &got); err != nil {
			t.Fatalf("%s 的 tool_result payload 不是合法 JSON: %v", want.id, err)
		}
		if got.ID != want.id || string(got.Content) != want.content || got.IsError == nil || *got.IsError != want.isError {
			t.Errorf("%s 的 tool_result = %s，期望 content=%q、isError=%t", want.id, payload, want.content, want.isError)
		}
	}
}

func TestPiEventParserUsageFromUpdateOnly(t *testing.T) {
	// 流中断（无 message_end）时 usage 仍取最后见到的 message_update 帧
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_update","usage":{"input":0,"output":0,"totalTokens":0,"cost":{"total":0}},"assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}`,
		`{"type":"message_update","usage":{"input":11,"output":22,"totalTokens":33,"cost":{"total":0.129653}},"assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"x"}}`,
	)
	outputs := map[string]string{}
	p.writeOutputs(outputs)
	if outputs["input_tokens"] != "11" || outputs["output_tokens"] != "22" || outputs["total_tokens"] != "33" {
		t.Fatalf("tokens = %v", outputs)
	}
	if outputs["cost_usd"] != "0.129653" {
		t.Fatalf("cost_usd = %q", outputs["cost_usd"])
	}
}

func TestPiEventParserSkipsGarbageLines(t *testing.T) {
	p := newPiEventParser()
	emitted := 0
	emit := func(stream, line string) { emitted++ }
	p.feed("", emit)
	p.feed("   ", emit)
	p.feed("不是 JSON", emit)
	p.feed(`{"type":"unknown_event","payload":123}`, emit)
	if emitted != 0 {
		t.Errorf("杂质行不应 emit，got %d", emitted)
	}
	if _, bad := p.streamError(); bad {
		t.Error("杂质行不应误判失败")
	}
}

func TestPiEventParserBlockOrder(t *testing.T) {
	// 块按 contentIndex 排序拼接（与到达顺序无关）
	p := newPiEventParser()
	feedLines(p,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":1,"content":"B"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"A"}}`,
	)
	if got := p.text(); got != "AB" {
		t.Fatalf("按 contentIndex 排序拼接，got %q", got)
	}
}
