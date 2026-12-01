import { useCallback, useEffect, useRef, useState } from "react";
import * as AgentService from "../../bindings/workflow-tool/internal/api/service.js";
import type { AgentConfig } from "../../bindings/workflow-tool/internal/api/models.js";

type AgentDraft = Omit<AgentConfig, "extra">;

interface AgentEditor {
  readonly config: AgentConfig | null;
  readonly draft: AgentDraft | null;
}

// 由 Provider 持有，切换视图不丢失配置草稿、保存结果和进行中的请求。
export function useAgentSettings() {
  const [{ config, draft }, setEditor] = useState<AgentEditor>({ config: null, draft: null });
  const [hasLoadError, setHasLoadError] = useState(false);
  const [hasSaveError, setHasSaveError] = useState(false);
  const [isSaving, setIsSaving] = useState(false);
  const loadPending = useRef(false);
  const savePending = useRef(false);

  const load = useCallback(() => {
    if (loadPending.current) return;
    loadPending.current = true;
    let getAgentConfig: typeof AgentService.GetAgentConfig | undefined;
    try {
      getAgentConfig = AgentService.GetAgentConfig;
    } catch {
      loadPending.current = false;
      return;
    }
    if (!getAgentConfig) {
      loadPending.current = false;
      return;
    }
    void getAgentConfig()
      .then((next) => setEditor((current) => ({ ...current, config: next })))
      .catch(() => setHasLoadError(true))
      .finally(() => { loadPending.current = false; });
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const update = (field: keyof AgentDraft, value: string) => {
    if (!config) return;
    setEditor((current) => {
      const baseConfig = current.config;
      if (!baseConfig) return current;
      const { baseUrl, authKey, model, subagentModel } = baseConfig;
      return {
        ...current,
        draft: { ...(current.draft ?? { baseUrl, authKey, model, subagentModel }), [field]: value },
      };
    });
  };

  const save = async () => {
    if (!draft || savePending.current) return;
    savePending.current = true;
    setIsSaving(true);
    setHasSaveError(false);
    try {
      const next: AgentConfig = {
        ...draft,
        // 与 Go 的 strings.TrimSpace 一致，保存后显示实际模型值。
        subagentModel: draft.subagentModel.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, ""),
        extra: undefined,
      };
      await AgentService.SetAgentConfig(next);
      setEditor((current) => {
        if (!current.draft || current.draft === draft) return { config: next, draft: null };
        if (current.draft.subagentModel !== draft.subagentModel || current.draft.subagentModel === next.subagentModel) {
          return { config: next, draft: current.draft };
        }
        return { config: next, draft: { ...current.draft, subagentModel: next.subagentModel } };
      });
    } catch {
      setHasSaveError(true);
    } finally {
      savePending.current = false;
      setIsSaving(false);
    }
  };

  const retryLoad = () => {
    setHasLoadError(false);
    void load();
  };

  return { values: draft ?? config, isDirty: draft !== null, isSaving, hasLoadError, hasSaveError, retryLoad, save, update };
}
