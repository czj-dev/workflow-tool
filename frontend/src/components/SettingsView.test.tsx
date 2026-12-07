import { describe, expect, it, vi, beforeEach } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18n from "../i18n";

const { mockGetAgentConfig, mockSetAgentConfig } = vi.hoisted(() => ({
  mockGetAgentConfig: vi.fn(),
  mockSetAgentConfig: vi.fn(),
}));

vi.mock("../../bindings/workflow-tool/internal/api/service.js", () => ({
  ListActions: vi.fn().mockResolvedValue({ actions: [], errors: [] }),
  ListAiTasks: vi.fn().mockResolvedValue({ tasks: [], errors: [] }),
  RunAction: vi.fn().mockResolvedValue(undefined),
  CancelAction: vi.fn(),
  GetGlobalConfig: vi.fn().mockResolvedValue({}),
  SetGlobalConfig: vi.fn().mockResolvedValue(undefined),
  GetAgentConfig: mockGetAgentConfig,
  SetAgentConfig: mockSetAgentConfig,
  GetVarReferenceCounts: vi.fn().mockResolvedValue({}),
  GetFragments: vi.fn().mockResolvedValue([]),
  SetFragments: vi.fn().mockResolvedValue(undefined),
  PickDirectory: vi.fn().mockResolvedValue(""),
  ListWorkflows: vi.fn().mockResolvedValue({ workflows: [], errors: [] }),
  RunWorkflow: vi.fn().mockResolvedValue(undefined),
  CancelWorkflow: vi.fn(),
}));
vi.mock("@wailsio/runtime", () => ({ Events: { On: () => () => ({}) } }));

import { SidebarProvider } from "@/components/ui/sidebar";
import { ThemeProvider } from "@/components/theme-provider";
import { ActionRunnerProvider } from "../context/ActionRunnerProvider";
import { SettingsView } from "./SettingsView";

const SAVED_CONFIG = { baseUrl: "http://gw:8000/v1", authKey: "k-123", model: "GLM-5.3-Flash", subagentModel: "GLM-Sub" };

beforeEach(async () => {
  mockGetAgentConfig.mockReset().mockResolvedValue(SAVED_CONFIG);
  mockSetAgentConfig.mockReset().mockResolvedValue(undefined);
  await i18n.changeLanguage("zh");
});

function renderView() {
  const withProviders = (showSettings: boolean) => (
    <SidebarProvider>
      <ThemeProvider>
        <ActionRunnerProvider>
          {showSettings && <SettingsView />}
        </ActionRunnerProvider>
      </ThemeProvider>
    </SidebarProvider>
  );
  const { rerender } = render(withProviders(true));
  return (showSettings: boolean) => rerender(withProviders(showSettings));
}

describe("SettingsView Agent 分区", () => {
  it("渲染 GetAgentConfig 返回的四个字段", async () => {
    renderView();
    expect(await screen.findByDisplayValue("http://gw:8000/v1")).toBeInTheDocument();
    expect(screen.getByDisplayValue("k-123")).toBeInTheDocument();
    expect(screen.getByDisplayValue("GLM-5.3-Flash")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "子代理模型" })).toHaveValue("GLM-Sub");
  });

  it("配置加载完成前禁止编辑，保存时保留原有密钥和模型", async () => {
    const user = userEvent.setup();
    let finishLoad: (config: typeof SAVED_CONFIG) => void = () => {};
    mockGetAgentConfig.mockImplementationOnce(() => new Promise((resolve) => { finishLoad = resolve; }));
    renderView();
    const field = screen.getByRole("textbox", { name: "子代理模型" });
    const save = screen.getByRole("button", { name: "保存 Agent 配置" });
    expect(field).toBeDisabled();
    expect(save).toBeDisabled();

    await act(async () => finishLoad(SAVED_CONFIG));
    expect(field).toBeEnabled();
    await user.type(field, "-X");
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenCalledWith({ ...SAVED_CONFIG, subagentModel: "GLM-Sub-X", extra: undefined });
  });

  it("加载失败时禁止编辑，重试成功后恢复", async () => {
    const user = userEvent.setup();
    mockGetAgentConfig.mockRejectedValueOnce(new Error("read failed"));
    renderView();
    expect(await screen.findByRole("alert")).toHaveTextContent("读取 Agent 配置失败");
    expect(screen.getByRole("textbox", { name: "子代理模型" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "重试读取" }));
    expect(await screen.findByDisplayValue("GLM-Sub")).toBeEnabled();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("Agent 绑定同步抛错时进入可重试的加载失败状态", async () => {
    const user = userEvent.setup();
    mockGetAgentConfig.mockImplementationOnce(() => {
      throw new Error("binding unavailable");
    });
    renderView();
    expect(await screen.findByRole("alert")).toHaveTextContent("读取 Agent 配置失败");
    expect(screen.getByRole("textbox", { name: "子代理模型" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "重试读取" }));
    expect(await screen.findByDisplayValue("GLM-Sub")).toBeEnabled();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("保存挂起时离开并返回设置页，等保存完成后才能用最新配置编辑", async () => {
    const user = userEvent.setup();
    let finishSave: () => void = () => {};
    mockSetAgentConfig.mockImplementationOnce(() => new Promise<void>((resolve) => { finishSave = resolve; }));
    const showSettings = renderView();
    await user.type(await screen.findByDisplayValue("GLM-5.3-Flash"), "-saved");
    await user.click(screen.getByRole("button", { name: "保存 Agent 配置" }));
    showSettings(false);
    showSettings(true);
    const field = screen.getByRole("textbox", { name: "子代理模型" });
    expect(screen.getByDisplayValue("GLM-5.3-Flash-saved")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "保存 Agent 配置" })).toBeDisabled();
    expect(mockSetAgentConfig).toHaveBeenCalledTimes(1);

    await act(async () => finishSave());
    expect(field).toBeEnabled();
    await user.type(field, "-next");
    await user.click(screen.getByRole("button", { name: "保存 Agent 配置" }));
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith({
      ...SAVED_CONFIG, model: "GLM-5.3-Flash-saved", subagentModel: "GLM-Sub-next", extra: undefined,
    });
  });

  it("离开设置页后保存失败，返回仍能看到错误并重试原草稿", async () => {
    const user = userEvent.setup();
    let rejectSave: (error: Error) => void = () => {};
    mockSetAgentConfig.mockImplementationOnce(() => new Promise<void>((_, reject) => { rejectSave = reject; }));
    const showSettings = renderView();
    await user.type(await screen.findByDisplayValue("GLM-Sub"), "-retry");
    await user.click(screen.getByRole("button", { name: "保存 Agent 配置" }));
    showSettings(false);
    await act(async () => rejectSave(new Error("write failed")));
    showSettings(true);

    expect(screen.getByRole("alert")).toHaveTextContent("保存 Agent 配置失败");
    expect(screen.getByRole("textbox", { name: "子代理模型" })).toHaveValue("GLM-Sub-retry");
    await user.click(screen.getByRole("button", { name: "保存 Agent 配置" }));
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith({ ...SAVED_CONFIG, subagentModel: "GLM-Sub-retry", extra: undefined });
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("保存后显示去除首尾空白的模型", async () => {
    const user = userEvent.setup();
    renderView();
    const field = await screen.findByDisplayValue("GLM-Sub");
    await user.clear(field);
    await user.type(field, "  GLM-New  ");
    await user.click(screen.getByRole("button", { name: "保存 Agent 配置" }));
    expect(field).toHaveValue("GLM-New");
  });

  it("密钥输入框遮蔽显示", async () => {
    renderView();
    const auth = await screen.findByDisplayValue("k-123");
    expect(auth).toHaveAttribute("type", "password");
  });

  it("仅在有草稿时允许保存，并提交完整配置", async () => {
    const user = userEvent.setup();
    renderView();
    const model = await screen.findByDisplayValue("GLM-5.3-Flash");
    const saveBtn = screen.getByRole("button", { name: "保存 Agent 配置" });
    expect(saveBtn).toBeDisabled();
    await user.type(model, "-X");
    expect(saveBtn).not.toBeDisabled();
    await user.click(saveBtn);
    expect(mockSetAgentConfig).toHaveBeenCalledWith({
      baseUrl: "http://gw:8000/v1",
      authKey: "k-123",
      model: "GLM-5.3-Flash-X",
      subagentModel: "GLM-Sub",
      extra: undefined,
    });
    expect(saveBtn).toBeDisabled();
  });

  it("保留保存失败的非法模型草稿，清空后可重试成功", async () => {
    const user = userEvent.setup();
    mockSetAgentConfig.mockRejectedValueOnce(new Error("invalid model"));
    renderView();
    const field = await screen.findByDisplayValue("GLM-Sub");
    const save = screen.getByRole("button", { name: "保存 Agent 配置" });
    await user.clear(field);
    await user.type(field, "bad model");
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith(expect.objectContaining({ subagentModel: "bad model" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("保存 Agent 配置失败");
    expect(field).toHaveValue("bad model");
    expect(save).toBeEnabled();

    await user.clear(field);
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith({
      baseUrl: "http://gw:8000/v1", authKey: "k-123", model: "GLM-5.3-Flash", subagentModel: "", extra: undefined,
    });
    await waitFor(() => expect(save).toBeDisabled());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("保存完成与新输入同时更新时，保留已保存模型和新输入", async () => {
    const user = userEvent.setup();
    let finishSave: () => void = () => {};
    const pendingSave = new Promise<void>((resolve) => { finishSave = resolve; });
    mockSetAgentConfig.mockReturnValueOnce(pendingSave);
    renderView();
    const model = await screen.findByDisplayValue("GLM-5.3-Flash");
    const subagent = screen.getByRole("textbox", { name: "子代理模型" });
    const save = screen.getByRole("button", { name: "保存 Agent 配置" });
    await user.type(model, "-saved");
    await user.click(save);

    await act(async () => {
      finishSave();
      await pendingSave;
      fireEvent.change(subagent, { target: { value: "GLM-Next" } });
    });

    expect(model).toHaveValue("GLM-5.3-Flash-saved");
    expect(subagent).toHaveValue("GLM-Next");
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith({ ...SAVED_CONFIG, model: "GLM-5.3-Flash-saved", subagentModel: "GLM-Next", extra: undefined });
  });

  it("保存期间编辑主模型，仍回显已保存的规范化子代理模型", async () => {
    const user = userEvent.setup();
    let finishSave: () => void = () => {};
    mockSetAgentConfig.mockImplementationOnce(() => new Promise<void>((resolve) => { finishSave = resolve; }));
    renderView();
    const subagent = await screen.findByDisplayValue("GLM-Sub");
    const model = screen.getByDisplayValue("GLM-5.3-Flash");
    const save = screen.getByRole("button", { name: "保存 Agent 配置" });

    await user.clear(subagent);
    await user.type(subagent, "  GLM-New  ");
    await user.click(save);
    await user.type(model, "-next");
    await act(async () => finishSave());

    expect(subagent).toHaveValue("GLM-New");
    expect(model).toHaveValue("GLM-5.3-Flash-next");
    expect(save).toBeEnabled();
  });

  it("保存期间阻止重复提交，完成后保留随后编辑的草稿", async () => {
    const user = userEvent.setup();
    let finishSave: () => void = () => {};
    mockSetAgentConfig.mockImplementationOnce(() => new Promise<void>((resolve) => { finishSave = resolve; }));
    renderView();
    const field = await screen.findByDisplayValue("GLM-5.3-Flash");
    const save = screen.getByRole("button", { name: "保存 Agent 配置" });
    await user.type(field, "-first");
    await user.click(save);
    await user.type(field, "-next");
    expect(save).toBeDisabled();
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenCalledTimes(1);
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith(expect.objectContaining({ model: "GLM-5.3-Flash-first" }));

    await act(async () => finishSave());
    expect(field).toHaveValue("GLM-5.3-Flash-first-next");
    expect(save).toBeEnabled();
    await user.click(save);
    expect(mockSetAgentConfig).toHaveBeenLastCalledWith(expect.objectContaining({ model: "GLM-5.3-Flash-first-next" }));
    await waitFor(() => expect(save).toBeDisabled());
  });
});
