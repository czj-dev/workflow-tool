package api

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"workflow-tool/internal/registry"
	"workflow-tool/internal/workflow"
)

func TestAndroidBuildMigratesXDZSBuildEntry(t *testing.T) {
	dir := t.TempDir()
	svc := New(registry.Load(filepath.Join("..", "..", "actions"), dir),
		workflow.Load(filepath.Join("..", "..", "workflows")), dir,
		filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	var build *ActionItem
	for _, action := range svc.ListActions().Actions {
		if action.ID == "xdzs-build-app" {
			t.Fatal("旧构建入口应退役，不能与通用动作并存")
		}
		if action.ID == "android-build" {
			build = &action
		}
	}
	if build == nil || len(build.Presets) != 2 {
		t.Fatalf("通用动作应包含 XDZS 两种项目预设：%+v", build)
	}
	for i, variant := range []string{"debug", "release"} {
		values := build.Presets[i].Values
		if values["PROJECT_DIR"] != "${XDZS_SPEECH_DIR}" || values["MODULE"] != ":vr-app" || values["VARIANT"] != variant {
			t.Fatalf("XDZS 预设未保留原项目构建配置：%+v", values)
		}
	}
	body, err := svc.GetWorkflowYaml("xdzs-debug-chain")
	if err != nil {
		t.Fatal(err)
	}
	def, err := workflow.ParseWorkflow([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	step := def.Steps[1]
	if step.ID != "build" || step.Action != "android-build" || step.Params["PROJECT_DIR"] != "${XDZS_SPEECH_DIR}" || step.Params["MODULE"] != ":vr-app" || step.Params["VARIANT"] != "debug" {
		t.Fatalf("调试链应显式使用通用构建入口：%+v", step)
	}
	if len(def.Steps) != 6 || def.Steps[0].Action != "xdzs-device-init" || def.Steps[2].ID != "find-apk" || def.Steps[3].Action != "adb-install" || def.Steps[4].Sleep != 10 || def.Steps[5].Action != "adb-debug-activity" {
		t.Fatalf("非构建步骤不应改变：%+v", def.Steps)
	}
}

func TestAndroidBuildWorkflowUsesStepParamsAndStopsOnBuildFailure(t *testing.T) {
	for _, exitCode := range []string{"0", "17"} {
		t.Run("CLI退出码="+exitCode, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			installAndroidBuildWorkflow(t, svc, dir)
			if err := svc.SetGlobalConfig(map[string]string{"ANDROID_PROJECT_DIR": dir}); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_ANDROID_EXIT", exitCode)
			if exitCode != "0" {
				t.Setenv("FAKE_ANDROID_STDERR", "compile-failed")
			}
			if err := svc.RunWorkflow("build-check", nil); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			calls := readAndroidBuildCalls(t, dir)
			want := []string{"build", "gradle://?:feature:app@demoDebug", "--", "--offline"}
			if len(calls) != 2 || calls[1].Cwd != dir || !slices.Equal(calls[1].Args, want) {
				t.Fatalf("工作流未正确传递构建输入：%+v", calls)
			}
			if got.TargetKind != "workflow" || got.TargetID != "build-check" {
				t.Fatalf("步骤输出应归属父工作流：%+v", got)
			}
			if exitCode == "0" {
				if got.Status != "succeeded" {
					t.Fatalf("构建成功应继续工作流：%+v", got)
				}
			} else {
				assertAndroidBuildError(t, svc, got, "compile-failed")
			}
			events, err := svc.GetRunEvents(got.ID)
			if err != nil {
				t.Fatal(err)
			}
			hasBuild, hasAfter := false, false
			for _, event := range events {
				hasBuild = hasBuild || event.Step == "0" && event.Stream == "stdout" && event.Line == "build-ok"
				hasAfter = hasAfter || event.Step == "1" && event.Stream == "stdout" && event.Line == "after-build"
			}
			if !hasBuild || hasAfter != (exitCode == "0") {
				t.Fatalf("构建日志应保留且失败时不得继续后续步骤：%+v", events)
			}
		})
	}
}

func TestAndroidBuildRunsXDZSPresetsAndAcceptsSingleRunOverride(t *testing.T) {
	cases := []struct {
		name        string
		index       int
		override    string
		wantVariant string
	}{
		{"Debug 预设", 0, "", "debug"},
		{"Release 预设", 1, "", "release"},
		{"单次覆盖", 0, "demoDebug", "demoDebug"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			if err := svc.SetGlobalConfig(map[string]string{"XDZS_SPEECH_DIR": dir}); err != nil {
				t.Fatal(err)
			}
			preset := svc.ListActions().Actions[0].Presets[tc.index]
			variant := preset.Values["VARIANT"]
			if tc.override != "" {
				variant = tc.override
			}
			params := map[string]any{"PROJECT_DIR": preset.Values["PROJECT_DIR"], "MODULE": preset.Values["MODULE"], "VARIANT": variant}
			if err := svc.RunAction("android-build", params); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			calls := readAndroidBuildCalls(t, dir)
			want := []string{"build", "gradle://?:vr-app@" + tc.wantVariant, "--"}
			if got.Status != "succeeded" || len(calls) != 2 || calls[1].Cwd != dir || !slices.Equal(calls[1].Args, want) {
				t.Fatalf("预设与覆盖应产生目标构建调用：run=%+v calls=%+v", got, calls)
			}
			if saved := svc.ListActions().Actions[0].Presets[tc.index]; saved.Values["VARIANT"] != preset.Values["VARIANT"] {
				t.Fatalf("单次覆盖不得修改保存的预设：%+v", saved)
			}
		})
	}
}

func installAndroidBuildWorkflow(t *testing.T, svc *Service, dir string) {
	t.Helper()
	workflowDir := filepath.Join(dir, "workflows")
	if err := os.Mkdir(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `id: build-check
title: 构建测试
steps:
  - id: build
    action: android-build
    params:
      PROJECT_DIR: '${ANDROID_PROJECT_DIR}'
      MODULE: ':feature:app'
      VARIANT: demoDebug
      BUILD_ARGS: '[{"flag":"--offline","values":[]}]'
  - id: after
    run: printf 'after-build\n'
`
	if err := os.WriteFile(filepath.Join(workflowDir, "build-check.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.ReloadWorkflows()
	if result := svc.ListWorkflows(); len(result.Errors) != 0 || len(result.Workflows) != 1 {
		t.Fatalf("工作流夹具加载失败：%+v", result)
	}
}
