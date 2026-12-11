package airun

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestBuildConfiguredHeadersReachModelsJSON 完整链路：config.yaml AI_HEADERS 原样落进
// 本次运行的 models.json——里面的 ${VAR} 不在 config 层展开，留给 pi 在请求时从子进程
// 环境变量解析；其余 config 键照常解到终值。AI_HEADERS 不属于 Agent 三键，不触发
// 迁移警告。
func TestBuildConfiguredHeadersReachModelsJSON(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	// 三键由 auth.json 提供：config.yaml 不残留三键，下面才好断言「零警告」。
	auth := map[string]string{
		cfgKeyBaseURL: global[cfgKeyBaseURL],
		cfgKeyAuthKey: global[cfgKeyAuthKey],
		cfgKeyModel:   global[cfgKeyModel],
	}
	delete(global, cfgKeyBaseURL)
	delete(global, cfgKeyAuthKey)
	delete(global, cfgKeyModel)
	global["DUCC_ID"] = "demo"
	global["DUCC_CUSTOM_HEADER"] = `{"agentId":"ducc:user:${DUCC_ID}"}` // 普通键：config 层解到终值
	global["NAME"] = "world"
	global["GREETING"] = "hello ${NAME}"
	global["X_REF"] = "${" + cfgKeyHeaders + "}"
	const rawHeaders = `{"comate_custom_header":"${DUCC_CUSTOM_HEADER}","X-Env":"${HEADER_TOKEN}",` +
		`"X-Literal":"from-config","X-Cmd":"!printf from-command","X-Date":"${CURRENT_DATE}"}`
	global[cfgKeyHeaders] = rawHeaders

	lt := loadTask(t, `
id: demo
title: 演示
prompt: 报文 ${DUCC_CUSTOM_HEADER}，问候 ${GREETING}，请求头 ${AI_HEADERS}
env:
  HEADER_TOKEN: from-task-env
`)
	r, err := Build(context.Background(), lt, Deps{
		BaseDir:     baseDir,
		AgentConfig: func() (map[string]string, error) { return auth, nil },
	}, Options{
		Global:   global,
		ExtraEnv: map[string]string{"HEADER_TOKEN": "from-step-env"}, // workflow / step 注入的 env
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer r.Cfg.CleanupAgentDir()

	// AI_HEADERS 里的 ${VAR}（config 键、内置变量都一样）原样写入，不在 config 层展开
	want := map[string]string{
		"comate_custom_header": "${DUCC_CUSTOM_HEADER}",
		"X-Env":                "${HEADER_TOKEN}",
		"X-Literal":            "from-config",
		"X-Cmd":                "!printf from-command",
		"X-Date":               "${CURRENT_DATE}",
	}
	if got := providerHeaders(t, r.Cfg.AgentDir); !reflect.DeepEqual(got, want) {
		t.Fatalf("运行快照的 headers = %+v, want %+v", got, want)
	}

	// 其余 config 键照常解到终值：被引用的 JSON 值完整地进了子进程 env，没被拼进 AI_HEADERS
	if got := r.Cfg.Inputs["DUCC_CUSTOM_HEADER"]; got != `{"agentId":"ducc:user:demo"}` {
		t.Errorf("Inputs[DUCC_CUSTOM_HEADER] = %v", got)
	}
	if r.Cfg.Prompt != `报文 {"agentId":"ducc:user:demo"}，问候 hello world，请求头 ${AI_HEADERS}` {
		t.Errorf("Prompt = %q（AI_HEADERS 不是变量，模板里引用应保留字面量）", r.Cfg.Prompt)
	}
	// AI_HEADERS 的原值同样进子进程 env
	if got := r.Cfg.Inputs[cfgKeyHeaders]; got != rawHeaders {
		t.Errorf("Inputs[%s] = %v，应是原值", cfgKeyHeaders, got)
	}
	// 别的 config 值引用 ${AI_HEADERS} 解不出（与密钥键同理），保留字面量
	if got := r.Cfg.Inputs["X_REF"]; got != "${"+cfgKeyHeaders+"}" {
		t.Errorf("Inputs[X_REF] = %v", got)
	}
	// 任务 env / step env 照常进 cfg.Env，供请求头里的 ${HEADER_TOKEN} 在请求时解析
	if r.Cfg.Env["HEADER_TOKEN"] != "from-step-env" {
		t.Errorf("Env[HEADER_TOKEN] = %q（step env 应覆盖任务 env）", r.Cfg.Env["HEADER_TOKEN"])
	}
	if len(r.Cfg.BuildWarnings) != 0 {
		t.Errorf("AI_HEADERS 不属于 Agent 三键，不应产生迁移警告: %v", r.Cfg.BuildWarnings)
	}
}

// TestBuildHeadersWithConfigResidentAgentKeys 三键与 AI_HEADERS 都留在 config.yaml：
// 迁移警告仍恰好一条（只报三键），AI_HEADERS 原样生效。
func TestBuildHeadersWithConfigResidentAgentKeys(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	global[cfgKeyHeaders] = `{"X-Literal":"from-config"}`
	r, err := Build(context.Background(), loadTask(t, "id: demo\ntitle: 演示\nprompt: hi\n"),
		Deps{BaseDir: baseDir}, Options{Global: global})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer r.Cfg.CleanupAgentDir()
	if got := providerHeaders(t, r.Cfg.AgentDir); !reflect.DeepEqual(got, map[string]string{"X-Literal": "from-config"}) {
		t.Errorf("运行快照的 headers = %+v", got)
	}
	if len(r.Cfg.BuildWarnings) != 1 || strings.Contains(r.Cfg.BuildWarnings[0], cfgKeyHeaders) {
		t.Errorf("迁移警告应恰一条且只报三键: %v", r.Cfg.BuildWarnings)
	}
}

// TestConfigValueVerbatim 两层谓词的分工：ConfigValueVerbatim 对外（动作 / 工作流的
// 变量层用它把非模板键留在 runner.ResolveGlobalExcept 之外），只有 AI_HEADERS——密钥键
// 不在其中，动作里经 config 值引用 ${AI_AUTH_KEY} 的既有用法不受影响；configKeptVerbatim
// 是 Build 内部解析 config 层时的谓词，另加密钥键。
func TestConfigValueVerbatim(t *testing.T) {
	if !ConfigValueVerbatim(cfgKeyHeaders) {
		t.Fatalf("%s 的值是 JSON、不是 config 层的模板，应原样保留", cfgKeyHeaders)
	}
	for _, key := range []string{cfgKeyAuthKey, cfgKeyBaseURL, cfgKeyPiBin, "USER", ""} {
		if ConfigValueVerbatim(key) {
			t.Errorf("%q 是普通的 config 模板键，不该被排除", key)
		}
	}
	if !configKeptVerbatim(cfgKeyHeaders) || !configKeptVerbatim(cfgKeyAuthKey) || configKeptVerbatim("USER") {
		t.Errorf("Build 内部的谓词 = ConfigValueVerbatim + 密钥键")
	}
}

// TestBuildRejectsInvalidConfiguredHeaders AI_HEADERS 写错：Build 早失败并指明键，
// 不建 agent 目录——配置错误不该留下运行目录。
func TestBuildRejectsInvalidConfiguredHeaders(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	global[cfgKeyHeaders] = `{"X-A":"1",}`
	_, err := Build(context.Background(), loadTask(t, "id: demo\ntitle: 演示\nprompt: hi\n"),
		Deps{BaseDir: baseDir}, Options{Global: global})
	if err == nil || !strings.Contains(err.Error(), "config.yaml "+cfgKeyHeaders) {
		t.Fatalf("AI_HEADERS 写错应早失败并指明键, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, piAgentDirName)); !os.IsNotExist(err) {
		t.Fatalf("早失败不应建 agent 目录: %v", err)
	}
}
