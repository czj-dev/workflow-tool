package api

import (
	"strings"
	"testing"
)

func TestAndroidBuildPreservesCLIExitCodeAndStderr(t *testing.T) {
	svc, dir := newAndroidBuildSvc(t)
	t.Setenv("FAKE_ANDROID_EXIT", "17")
	t.Setenv("FAKE_ANDROID_STDERR", "compile-failed")
	if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir}); err != nil {
		t.Fatal(err)
	}
	got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
	assertAndroidBuildError(t, svc, got, "compile-failed")
	if got.ExitCode != 17 {
		t.Fatalf("构建失败应保留 CLI 退出码：%+v", got)
	}
}

func TestAndroidBuildCancellationAndTimeoutKeepCapturedOutput(t *testing.T) {
	for _, isTimeout := range []bool{false, true} {
		name := "取消"
		if isTimeout {
			name = "超时"
		}
		t.Run(name, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			t.Setenv("FAKE_ANDROID_BLOCK", "1")
			if isTimeout {
				body, err := svc.GetActionYaml("android-build")
				if err != nil {
					t.Fatal(err)
				}
				// 给能力探测和 jq 启动留出余量，避免 race 构建尚未输出就被 1s 上限杀掉。
				const testBuildTimeout = "timeout: 3s"
				if _, err := svc.SetActionYaml("android-build", strings.Replace(body, "timeout: 10m", testBuildTimeout, 1)); err != nil {
					t.Fatal(err)
				}
			}
			if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir}); err != nil {
				t.Fatal(err)
			}
			waitAndroidBuildOutput(t, svc)
			if !isTimeout {
				svc.CancelAction("android-build")
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			if isTimeout && (got.Status != "failed" || !strings.Contains(got.Reason, "超时")) || !isTimeout && got.Status != "cancelled" {
				t.Fatalf("构建终止的结论错误：%+v", got)
			}
			if got.ExitCode == 0 || len(readAndroidBuildCalls(t, dir)) != 2 {
				t.Fatalf("终止后不得成功或再次调用 CLI：%+v", got)
			}
			waitAndroidBuildOutput(t, svc)
		})
	}
}

func waitAndroidBuildOutput(t *testing.T, svc *Service) {
	t.Helper()
	waitRuns(t, svc, 1, func(runs []RunItem) bool {
		events, err := svc.GetRunEvents(runs[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.Stream == "stdout" && event.Line == "build-ok" {
				return true
			}
		}
		return false
	})
}
