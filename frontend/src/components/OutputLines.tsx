import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import type { OutputLineItem } from "../types/events";
import { ResolveTreeClick, ResolveTreeClickMulti } from "../../bindings/workflow-tool/internal/api/service.js";
import { useActionRunner } from "../hooks/useActionRunner";
import { TreeBlock } from "./TreeBlock";

// 共享的输出行渲染：action 的 OutputConsole 与 workflow step 卡片都用它，
// 保证 stderr 着色 / 退出码行着色两边一致（progress 行的 \r 覆盖已在 foldOutputLine 处理）。
// 行项是联合类型：文本/进度行照旧渲染，树帧行原地渲染 TreeBlock（第三种内容形态）。
interface OutputLinesProps {
  lines: OutputLineItem[];
  // 非空时把末行按退出码着色（成功→success，失败→destructive）
  exitCode?: number;
  className?: string;
}

export function OutputLines({ lines, exitCode, className }: OutputLinesProps) {
  const { t } = useTranslation();
  const { actions, runAction, isRunning, currentId } = useActionRunner();
  const stderrPrefix = t("output.stderrPrefix");
  const lastIdx = lines.length - 1;

  return (
    <>
      {lines.map((item, i) => {
        if (item.kind === "tree") {
          const source = item.frame.source;
          const click = actions.find((action) => action.id === source?.actionId)?.hmi?.tree?.click;
          const runResolved = async (result: Awaited<ReturnType<typeof ResolveTreeClick>>) => {
            if (isRunning(result.action)) throw new Error(t("tree.actionRunning"));
            // 追加模式仅在目标 = 当前视图动作（自指）时启用：output 订阅按 currentId，
            // 非自指的目标运行输出不在当前事件流上，只能走原前台路径（清空重来）。
            await runAction(result.action, result.params, false, Object.keys(result.params), result.action === currentId);
          };
          return (
            <TreeBlock
              key={`tree-${item.id}`}
              frame={item.frame}
              onLeafClick={click && source ? async (node) => {
                const result = await ResolveTreeClick(source.actionId, node as unknown as Record<string, unknown>, source.params);
                await runResolved(result);
              } : undefined}
              multi={!!click?.multi}
              onSelectionSubmit={click?.multi && source ? async (nodes) => {
                const result = await ResolveTreeClickMulti(
                  source.actionId,
                  nodes as unknown as Record<string, unknown>[],
                  source.params,
                );
                await runResolved(result);
              } : undefined}
            />
          );
        }
        let cls = "text-foreground";
        if (exitCode !== undefined && i === lastIdx) {
          cls = exitCode === 0 ? "text-success" : "text-destructive font-medium";
        } else if (stderrPrefix && item.text.startsWith(stderrPrefix)) {
          cls = "text-destructive/80";
        }
        return (
          <span key={i} className={cn("block", cls, className)}>
            {item.text || " "}
          </span>
        );
      })}
    </>
  );
}
