package airun

import (
	"context"
	"testing"
)

func TestBuildIgnoresUnknownAuthKeysBeforeExpansionAndPISetup(t *testing.T) {
	dir := t.TempDir()
	global := piGlobal(t, dir, "")
	global["AI_CUSTOM"] = "from-config"
	auth := map[string]string{
		cfgKeyPiBin:      "must-not-replace-pi",
		"AI_CUSTOM":      "must-not-override-config",
		"AI_FUTURE_TEST": "must-not-reach-pi",
	}
	lt := loadTask(t, "id: demo\ntitle: 演示\nprompt: ${AI_CUSTOM} ${AI_FUTURE_TEST}\n")

	r, err := Build(context.Background(), lt, Deps{
		BaseDir:     dir,
		AgentConfig: func() (map[string]string, error) { return auth, nil },
	}, Options{Global: global})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Cfg.CleanupAgentDir()

	if r.Cfg.PiBin != global[cfgKeyPiBin] || r.Cfg.Prompt != "from-config ${AI_FUTURE_TEST}" {
		t.Fatalf("未知 auth 键不应覆盖可执行文件或进入模板: %q / %q", r.Cfg.PiBin, r.Cfg.Prompt)
	}
	if _, ok := r.Cfg.Inputs["AI_FUTURE_TEST"]; ok {
		t.Fatal("未知 auth 键不应进入 AI 运行环境")
	}
	if global["AI_CUSTOM"] != "from-config" || auth["AI_CUSTOM"] != "must-not-override-config" {
		t.Fatal("Build 不应修改调用方的配置")
	}
}
