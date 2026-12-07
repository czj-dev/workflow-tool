import { useId } from "react";
import { useTranslation } from "react-i18next";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { FloppyDiskIcon } from "@hugeicons/core-free-icons";
import { IconButton } from "./IconButton";
import { useTheme } from "@/components/theme-provider";
import { useActionRunner } from "../hooks/useActionRunner";

// 等宽大写 eyebrow：和 AppSidebar / GlobalConfigEditor 同构
const EYEBROW =
  "font-mono text-[11px] font-semibold uppercase tracking-[0.16em] text-muted-foreground/80";

// 设置页：主题 segmented (Light/Dark/System) + 语言 segmented (中文/English) +
// Agent 配置（用户级 auth.json，密钥遮蔽输入）+ 内容管理。
// 原先散落在侧边栏 Footer 的 cycleTheme + 语言切换归拢于此，释放 Sidebar 空间。
export function SettingsView() {
  const { t, i18n } = useTranslation();
  const { theme, setTheme } = useTheme();
  const { setView, agentSettings } = useActionRunner();
  const { values, isDirty, isSaving, hasLoadError, hasSaveError, update, save, retryLoad } = agentSettings;
  const lang = i18n.language?.startsWith("zh") ? "zh" : "en";

  const handleLang = (v: string) => {
    i18n.changeLanguage(v);
    localStorage.setItem("lang", v);
  };

  const agentFieldId = useId();

  return (
    <main className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex items-center gap-2 border-b px-4 py-2">
        <SidebarTrigger />
        <h1 className="text-sm font-semibold">{t("settings.title")}</h1>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="p-6 space-y-8 max-w-md">
          {/* 主题 */}
          <section className="space-y-2">
            <label className={EYEBROW}>{t("settings.theme")}</label>
            <Tabs value={theme} onValueChange={(v) => setTheme(v as "light" | "dark" | "system")}>
              <TabsList>
                <TabsTrigger value="light">{t("theme.light")}</TabsTrigger>
                <TabsTrigger value="dark">{t("theme.dark")}</TabsTrigger>
                <TabsTrigger value="system">{t("theme.system")}</TabsTrigger>
              </TabsList>
            </Tabs>
          </section>

          {/* 语言 */}
          <section className="space-y-2">
            <label className={EYEBROW}>{t("settings.language")}</label>
            <Tabs value={lang} onValueChange={handleLang}>
              <TabsList>
                <TabsTrigger value="zh">中文</TabsTrigger>
                <TabsTrigger value="en">English</TabsTrigger>
              </TabsList>
            </Tabs>
          </section>

          {/* Agent 配置存用户级 auth.json（0600），不进应用打包。 */}
          <section className="space-y-2">
            <div className="flex items-center justify-between">
              <label className={EYEBROW}>{t("settings.agent")}</label>
              <IconButton
                icon={FloppyDiskIcon}
                label={t("settings.agentSave")}
                variant={isDirty ? "default" : "outline"}
                dot={isDirty}
                disabled={!isDirty || isSaving}
                onClick={save}
              />
            </div>
            <div className="space-y-1.5">
              <label htmlFor={`${agentFieldId}-base-url`} className="text-xs text-muted-foreground">{t("settings.agentBaseUrl")}</label>
              <Input
                id={`${agentFieldId}-base-url`}
                className="h-8 font-mono text-xs"
                disabled={!values}
                value={values?.baseUrl ?? ""}
                onChange={(e) => update("baseUrl", e.target.value)}
                placeholder={t("settings.agentBaseUrlPlaceholder")}
              />
            </div>
            <div className="space-y-1.5">
              <label htmlFor={`${agentFieldId}-auth-key`} className="text-xs text-muted-foreground">{t("settings.agentAuthKey")}</label>
              <Input
                id={`${agentFieldId}-auth-key`}
                className="h-8 font-mono text-xs"
                type="password"
                disabled={!values}
                value={values?.authKey ?? ""}
                onChange={(e) => update("authKey", e.target.value)}
                placeholder={t("settings.agentAuthKeyPlaceholder")}
              />
            </div>
            <div className="space-y-1.5">
              <label htmlFor={`${agentFieldId}-model`} className="text-xs text-muted-foreground">{t("settings.agentModel")}</label>
              <Input
                id={`${agentFieldId}-model`}
                className="h-8 font-mono text-xs"
                disabled={!values}
                value={values?.model ?? ""}
                onChange={(e) => update("model", e.target.value)}
                placeholder={t("settings.agentModelPlaceholder")}
              />
            </div>
            <div className="space-y-1.5">
              <label htmlFor={`${agentFieldId}-subagent-model`} className="text-xs text-muted-foreground">
                {t("settings.agentSubagentModel")}
              </label>
              <Input
                id={`${agentFieldId}-subagent-model`}
                className="h-8 font-mono text-xs"
                disabled={!values}
                value={values?.subagentModel ?? ""}
                onChange={(e) => update("subagentModel", e.target.value)}
                placeholder={t("settings.agentSubagentModelPlaceholder")}
              />
            </div>
            {hasLoadError && (
              <div className="flex flex-wrap items-center gap-2">
                <p role="alert" className="text-xs text-destructive">{t("settings.agentLoadError")}</p>
                <Button variant="outline" size="sm" onClick={retryLoad}>
                  {t("settings.agentLoadRetry")}
                </Button>
              </div>
            )}
            {hasSaveError && <p role="alert" className="text-xs text-destructive">{t("settings.agentSaveError")}</p>}
            <p className="font-mono text-[11px] leading-relaxed text-muted-foreground/80">
              {t("settings.agentHint")}
            </p>
          </section>

          {/* 内容管理：全页片段视图的唯一入口（日常取用走 ⌘/Ctrl+K 抽屉） */}
          <section className="space-y-2">
            <label className={EYEBROW}>{t("settings.content")}</label>
            <Button variant="outline" onClick={() => setView("fragments")}>
              {t("settings.manageFragments")}
            </Button>
          </section>
        </div>
      </div>
    </main>
  );
}
