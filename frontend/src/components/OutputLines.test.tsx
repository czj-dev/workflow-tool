import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { OutputLines } from "./OutputLines";
import type { OutputLineItem } from "../types/events";

const { resolveTreeClick, runAction, isRunning } = vi.hoisted(() => ({
  resolveTreeClick: vi.fn(), runAction: vi.fn(), isRunning: vi.fn(),
}));
vi.mock("../../bindings/workflow-tool/internal/api/service.js", () => ({
  ResolveTreeClick: resolveTreeClick,
}));
// currentId 与 actions 可配置：默认非自指（browse 出树、download 是目标），
// 自指用例（目标 === currentId）单独改配置，验证 append 参数。
let mockCurrentId: string | null = "browse";
let mockActions: unknown[] = [{ id: "browse", hmi: { tree: { click: { action: "download" } } } }];
vi.mock("../hooks/useActionRunner", () => ({
  useActionRunner: () => ({
    actions: mockActions,
    runAction, isRunning,
    currentId: mockCurrentId,
  }),
}));

const lines: OutputLineItem[] = [{
  kind: "tree", id: 0,
  frame: {
    nodes: [{ label: "root", kind: "dir", children: [{ label: "a.log", path: "logs/a.log" }] }],
    source: { actionId: "browse", params: { ZIP_NAME: "logs.zip" }, protocol: "script" },
  },
}];

beforeEach(() => {
  mockCurrentId = "browse";
  mockActions = [{ id: "browse", hmi: { tree: { click: { action: "download" } } } }];
  resolveTreeClick.mockReset().mockResolvedValue({ action: "download", params: { FILE: "logs/a.log" } });
  runAction.mockReset().mockResolvedValue(undefined);
  isRunning.mockReset().mockReturnValue(false);
});

describe("OutputLines tree click", () => {
  it("将来源参数和节点交给后端映射并运行目标动作", async () => {
    render(<OutputLines lines={lines} />);
    await userEvent.click(screen.getByText("a.log"));
    await waitFor(() => expect(runAction).toHaveBeenCalledWith("download", { FILE: "logs/a.log" }, false, ["FILE"], false));
    expect(resolveTreeClick).toHaveBeenCalledWith("browse", { label: "a.log", path: "logs/a.log" }, { ZIP_NAME: "logs.zip" });
  });

  it("自指点击（目标 === currentId）走追加模式", async () => {
    mockCurrentId = "download";
    mockActions = [{ id: "download", hmi: { tree: { click: { action: "download" } } } }];
    const selfLines: OutputLineItem[] = [{
      kind: "tree", id: 0,
      frame: {
        nodes: [{ label: "root", kind: "dir", children: [{ label: "a.log", path: "logs/a.log" }] }],
        source: { actionId: "download", params: { ZIP_NAME: "logs.zip" }, protocol: "script" },
      },
    }];
    render(<OutputLines lines={selfLines} />);
    await userEvent.click(screen.getByText("a.log"));
    await waitFor(() => expect(runAction).toHaveBeenCalledWith("download", { FILE: "logs/a.log" }, false, ["FILE"], true));
  });

  it("映射失败时保留原树且不执行动作", async () => {
    resolveTreeClick.mockRejectedValue(new Error("bad mapping"));
    render(<OutputLines lines={lines} />);
    await userEvent.click(screen.getByText("a.log"));
    expect(await screen.findByText("Error: bad mapping")).toBeInTheDocument();
    expect(runAction).not.toHaveBeenCalled();
    expect(screen.getByText("a.log")).toBeInTheDocument();
  });

  it("目标正在运行时保留原树", async () => {
    isRunning.mockReturnValue(true);
    render(<OutputLines lines={lines} />);
    await userEvent.click(screen.getByText("a.log"));
    await waitFor(() => expect(resolveTreeClick).toHaveBeenCalled());
    expect(runAction).not.toHaveBeenCalled();
  });
});
