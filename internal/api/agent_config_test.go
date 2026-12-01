package api

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"workflow-tool/internal/runstore"
	"workflow-tool/internal/target"
)

// newAgentSvc 返回假 pi 环境及其临时用户目录。
func newAgentSvc(t *testing.T) (*Service, string) {
	t.Helper()
	svc, _ := newAiSvc(t, "")
	return svc, filepath.Dir(svc.authPath)
}

func TestGetAgentConfigMissingFileIsEmpty(t *testing.T) {
	svc, userDir := newAgentSvc(t)
	cfg, err := svc.GetAgentConfig()
	if err != nil {
		t.Fatalf("auth.json 不存在应是空表单: %v", err)
	}
	if cfg.BaseURL != "" || cfg.AuthKey != "" || cfg.Model != "" || cfg.SubagentModel != "" || cfg.Extra != nil {
		t.Fatalf("空表单 = %+v", cfg)
	}
	// 读取不落盘：auth.json 不因打开设置页而被创建
	if _, err := os.Stat(filepath.Join(userDir, "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("读取不应创建 auth.json: %v", err)
	}
}

func TestSetAgentConfigRoundTrip(t *testing.T) {
	svc, userDir := newAgentSvc(t)
	in := AgentConfig{
		BaseURL:       "http://oneapi.example/v1",
		AuthKey:       "k-test",
		Model:         "GLM-5.3-Flash",
		SubagentModel: "GLM-Sub",
		Extra:         map[string]string{"AI_FUTURE_KEY": "v"},
	}
	if err := svc.SetAgentConfig(in); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(userDir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("auth.json 权限 = %v want 0600", fi.Mode().Perm())
	}
	raw, err := os.ReadFile(filepath.Join(userDir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"AI_BASE_URL", "AI_AUTH_KEY", "AI_MODEL", "SUBAGENT_MODEL", "AI_FUTURE_KEY"} {
		if !strings.Contains(string(raw), k) {
			t.Fatalf("auth.json 应含键 %s: %s", k, raw)
		}
	}
	got, err := svc.GetAgentConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.BaseURL != in.BaseURL || got.AuthKey != in.AuthKey || got.Model != in.Model || got.SubagentModel != in.SubagentModel {
		t.Fatalf("回读不符: %+v", got)
	}
	if got.Extra != nil {
		t.Fatalf("未知键不应返回前端: %+v", got.Extra)
	}
	stored, err := os.ReadFile(filepath.Join(userDir, "auth.json"))
	if err != nil || !strings.Contains(string(stored), "AI_FUTURE_KEY") {
		t.Fatalf("未知键仍应保留在 auth.json: %s (%v)", stored, err)
	}
}

func TestSetAgentConfigKeepsUnknownKeysNotSentBack(t *testing.T) {
	svc, userDir := newAgentSvc(t)
	if err := svc.SetAgentConfig(AgentConfig{
		BaseURL: "u", AuthKey: "k", Model: "m",
		Extra: map[string]string{"AI_X": "1"},
	}); err != nil {
		t.Fatal(err)
	}
	// 前端没带 Extra 保存（表单只回传已知字段）：文件里的未知键不丢
	if err := svc.SetAgentConfig(AgentConfig{BaseURL: "u2", AuthKey: "k2", Model: "m2"}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetAgentConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Extra != nil {
		t.Fatalf("未知键不应返回前端: %+v", got.Extra)
	}
	stored, err := os.ReadFile(filepath.Join(userDir, "auth.json"))
	if err != nil || !strings.Contains(string(stored), `"AI_X": "1"`) {
		t.Fatalf("未回传的未知键应继续保留在 auth.json: %s (%v)", stored, err)
	}
}

func TestAgentConfigCorruptFileErrorsAndRefusesOverwrite(t *testing.T) {
	svc, userDir := newAgentSvc(t)
	if err := os.WriteFile(filepath.Join(userDir, "auth.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetAgentConfig(); err == nil {
		t.Fatal("损坏的 auth.json 读取应报错")
	}
	if err := svc.SetAgentConfig(AgentConfig{Model: "m"}); err == nil {
		t.Fatal("损坏的 auth.json 上保存应被拒绝（不覆盖）")
	}
	if raw, _ := os.ReadFile(filepath.Join(userDir, "auth.json")); string(raw) != "{broken" {
		t.Fatalf("拒绝覆盖时文件不应被改动: %s", raw)
	}
}

// TestRunAiUsesAgentConfig 验证 RunAi 每次读取保存的 Agent 配置，清空子代理模型后回退到全局值。
func TestRunAiUsesAgentConfig(t *testing.T) {
	svc, _ := newAgentSvc(t)
	bin := svc.GetGlobalConfig()["AI_PI_BIN"]
	if err := svc.SetGlobalConfig(map[string]string{
		"AI_PI_BIN": bin, "SUBAGENT_MODEL": "M-FALLBACK",
	}); err != nil {
		t.Fatal(err)
	}

	const taskID = "t-ask"
	isIdle := func(runs []RunItem) bool {
		// 运行记录先进入终态，执行 goroutine 随后释放目标锁。
		return allSettled(runs) && !svc.aiRunning.held(taskID) && !svc.locks.Busy(target.AI, taskID)
	}
	t.Cleanup(func() {
		svc.CancelAi(taskID)
		waitRuns(t, svc, 0, isIdle)
	})
	run := func(count int) RunItem {
		t.Helper()
		if err := svc.RunAi(taskID, map[string]any{"TOPIC": "Go"}); err != nil {
			t.Fatal(err)
		}
		return waitRuns(t, svc, count, isIdle)[0]
	}
	if got := run(1); got.Status != runstore.StatusFailed {
		t.Fatalf("config 与 auth 都无三键时应失败: %+v", got)
	}

	cfg := AgentConfig{BaseURL: "http://oneapi.example/v1", AuthKey: "k-test", Model: "M-TEST"}
	withSubagent := cfg
	withSubagent.SubagentModel = "M-SUB"
	if err := svc.SetAgentConfig(withSubagent); err != nil {
		t.Fatal(err)
	}
	assertRunSubagentModel(t, svc, run(2), "M-SUB")

	if err := svc.SetAgentConfig(cfg); err != nil {
		t.Fatal(err)
	}
	assertRunSubagentModel(t, svc, run(3), "M-FALLBACK")
}

func assertRunSubagentModel(t *testing.T, svc *Service, got RunItem, model string) {
	t.Helper()
	if got.Status != runstore.StatusSucceeded {
		t.Fatalf("子代理模型为 %q 的运行应成功: %+v", model, got)
	}
	events, err := svc.GetRunEvents(got.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantLine := "SUBAGENT_MODEL<workflow-tool/" + model + ">"
	if !slices.ContainsFunc(events, func(event runstore.Event) bool {
		return event.Stream == "stderr" && event.Line == wantLine
	}) {
		t.Errorf("pi 进程未收到子代理模型选择器 %q", wantLine)
	}
	modelLine := "PI_MODELS<"
	for _, event := range events {
		if event.Stream == "stderr" && strings.HasPrefix(event.Line, modelLine) {
			modelLine = event.Line
			break
		}
	}
	if modelLine == "PI_MODELS<" {
		t.Fatal("pi 进程未读取本次运行的 models.json")
	}
	for _, want := range []string{"\"id\": \"M-TEST\"", "\"id\": \"" + model + "\""} {
		if !strings.Contains(modelLine, want) {
			t.Errorf("本次运行 models.json 缺少模型 %q: %s", want, modelLine)
		}
	}
}

func TestSetAgentConfigConcurrentUpdatesPreserveUnknownKeys(t *testing.T) {
	svc, userDir := newAgentSvc(t)
	const writers = 32
	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			errs <- svc.SetAgentConfig(AgentConfig{
				BaseURL: "http://example/v1",
				AuthKey: "secret",
				Model:   "main",
				Extra:   map[string]string{fmt.Sprintf("AI_CONCURRENT_%d", index): "kept"},
			})
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(filepath.Join(userDir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < writers; i++ {
		key := fmt.Sprintf(`"AI_CONCURRENT_%d": "kept"`, i)
		if !strings.Contains(string(stored), key) {
			t.Fatalf("并发保存丢失字段 %s: %s", key, stored)
		}
	}
}

func TestSetAgentConfigSubagentModelClearsAndRejectsInvalid(t *testing.T) {
	svc, _ := newAgentSvc(t)
	if err := svc.SetAgentConfig(AgentConfig{
		Model: "main", SubagentModel: " ok ", Extra: map[string]string{"FUTURE": "v", "SUBAGENT_MODEL": "other"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetAgentConfig(AgentConfig{SubagentModel: "bad model"}); err == nil {
		t.Fatal("应拒绝非法模型")
	}
	got, err := svc.GetAgentConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "main" || got.SubagentModel != "ok" || got.Extra != nil {
		t.Fatalf("已保存配置没有按公开字段返回: %+v", got)
	}
	if err := svc.SetAgentConfig(AgentConfig{Model: "main"}); err != nil {
		t.Fatal(err)
	}
	got, err = svc.GetAgentConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.SubagentModel != "" || got.Extra != nil {
		t.Fatalf("清空后公开配置不符: %+v", got)
	}
	stored, err := os.ReadFile(filepath.Join(filepath.Dir(svc.authPath), "auth.json"))
	if err != nil || !strings.Contains(string(stored), `"FUTURE": "v"`) {
		t.Fatalf("清空子代理模型不应删除未知键: %s (%v)", stored, err)
	}
}
