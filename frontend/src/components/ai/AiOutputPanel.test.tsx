import { describe, expect, it } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { AiOutputPanel } from "./AiOutputPanel";
import type { AiPanelState } from "../../lib/reduceStream";

function answerState(text: string, isStreaming = false): AiPanelState {
  return {
    segments: [{ kind: "answer", startedAt: 0, durationMs: isStreaming ? null : 1000, text }],
    readout: null,
    streaming: isStreaming,
  };
}

it("完整裸 JSON 对象渲染为已有 JSON 代码块，点击复制按钮复制不含围栏的纯 JSON", async () => {
  // 准备：只使用浏览器剪贴板桩，真实渲染面板与 Markdown、代码块。
  const user = userEvent.setup();
  render(
    <AiOutputPanel
      prompt=""
      state={{
        segments: [{
          kind: "answer",
          startedAt: 0,
          durationMs: 1000,
          text: `{
  "message": "你好",
  "count": 2
}`,
        }],
        readout: null,
        streaming: false,
      }}
    />,
  );

  // 断言：沿用现有代码块的公开复制标签与 JSON 语言标识。
  const copyButton = screen.getByRole("button", { name: "Copy code" });
  const codeBlock = screen.getByRole("figure");
  expect(within(codeBlock).getByText("json")).toBeInTheDocument();

  // 操作与断言：独立 JSON 字面量校验剪贴板内容，不能带 Markdown 围栏。
  await user.click(copyButton);
  expect(await navigator.clipboard.readText()).toBe(`{
  "message": "你好",
  "count": 2
}`);
});

it("裸 JSON 数组可复制，保留大整数、中文与原始格式", async () => {
  const user = userEvent.setup();
  render(<AiOutputPanel prompt="" state={answerState(' \n[{"id":9007199254740993,"title":"你好","literal":"```"}]\n ')} />);

  await user.click(screen.getByRole("button", { name: "Copy code" }));
  expect(await navigator.clipboard.readText()).toBe('[{"id":9007199254740993,"title":"你好","literal":"```"}]');
});

describe("非完整 JSON 保留原来的正文渲染", () => {
  it.each([
    ["普通正文", "报告已完成", "报告已完成"],
    ["混合正文", '报告如下：{"total":7}', '报告如下：{"total":7}'],
    ["无效对象", "{这不是 JSON}", "{这不是 JSON}"],
    ["半截对象", '{"total":', '"total":'],
    ["半截数组", '[{"total":7}', '"total":7'],
    ["字符串标量", '"报告已完成"', "报告已完成"],
    ["空正文", "", "…"],
  ])("%s 不被当作 JSON 代码块", (_name, text, visibleText) => {
    const view = render(<AiOutputPanel prompt="" state={answerState(text)} />);

    expect(screen.queryByRole("figure")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy code" })).not.toBeInTheDocument();
    expect(view.container).toHaveTextContent(visibleText);
  });
});

it("流式 JSON 未完成时显示正文，完整后显示 JSON 视图且仍可继续更新", async () => {
  const user = userEvent.setup();
  const view = render(<AiOutputPanel prompt="" state={answerState('{"total":', true)} />);
  expect(screen.getByText('{"total":')).toBeInTheDocument();
  expect(screen.queryByRole("figure")).not.toBeInTheDocument();

  view.rerender(<AiOutputPanel prompt="" state={answerState('{"total":7}', true)} />);
  await user.click(screen.getByRole("button", { name: "Copy code" }));
  expect(await navigator.clipboard.readText()).toBe('{"total":7}');

  view.rerender(<AiOutputPanel prompt="" state={answerState('{"total":7} 以上是报告', true)} />);
  expect(screen.getByText('{"total":7} 以上是报告')).toBeInTheDocument();
  expect(screen.queryByRole("figure")).not.toBeInTheDocument();
});

it("已有 Markdown JSON 代码块仍然显示并复制一次", async () => {
  const user = userEvent.setup();
  render(<AiOutputPanel prompt="" state={answerState('```json\n{"total":7}\n```')} />);

  expect(screen.getAllByRole("figure")).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "Copy code" }));
  expect(await navigator.clipboard.readText()).toBe('{"total":7}');
});
