package airun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// piKeys 造一份三键齐全的 config 快照（值是测试假值，非真实密钥）。
func piKeys() map[string]string {
	return map[string]string{
		cfgKeyBaseURL: "http://oneapi.example/v1",
		cfgKeyAuthKey: "k-very-secret",
		cfgKeyModel:   "GLM-5.3-Flash",
	}
}

// fakeBin 造一个存在且带执行位的假可执行文件，返回路径。
func fakeBin(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestResolvePiBinOrder 探测优先级：AI_PI_BIN > <BaseDir>/pi/pi > PATH；全缺报错。
func TestResolvePiBinOrder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("探测用 unix 执行位语义")
	}
	baseDir := t.TempDir()
	global := piKeys()
	bundled := fakeBin(t, filepath.Join(baseDir, "pi", "pi"))
	pathDir := t.TempDir()
	onPath := fakeBin(t, filepath.Join(pathDir, "pi"))
	t.Setenv("PATH", pathDir)

	// 显式 AI_PI_BIN 优先于 bundled 与 PATH
	explicit := fakeBin(t, filepath.Join(t.TempDir(), "pi-explicit"))
	global[cfgKeyPiBin] = explicit
	if got, err := resolvePiBin(global, baseDir); err != nil || got != explicit {
		t.Fatalf("AI_PI_BIN 应最优先: %q %v", got, err)
	}

	// 未配 AI_PI_BIN：bundled 优先于 PATH
	delete(global, cfgKeyPiBin)
	if got, err := resolvePiBin(global, baseDir); err != nil || got != bundled {
		t.Fatalf("bundled 应优先于 PATH: %q %v", got, err)
	}

	// bundled 不存在：PATH 兜底
	if err := os.Remove(bundled); err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePiBin(global, baseDir); err != nil || got != onPath {
		t.Fatalf("PATH 应兜底: %q %v", got, err)
	}

	// AI_PI_BIN 指向不存在的文件：早失败
	global[cfgKeyPiBin] = filepath.Join(t.TempDir(), "no-such-pi")
	if _, err := resolvePiBin(global, baseDir); err == nil || !strings.Contains(err.Error(), cfgKeyPiBin) {
		t.Fatalf("AI_PI_BIN 失效应报错, got %v", err)
	}

	// 全缺：报错
	delete(global, cfgKeyPiBin)
	t.Setenv("PATH", t.TempDir())
	if _, err := resolvePiBin(piKeys(), baseDir); err == nil || !strings.Contains(err.Error(), "pi") {
		t.Fatalf("全缺应报错, got %v", err)
	}
}

// TestValidatePIConfig 三键缺任一早失败；齐全时返回 trim 后的 baseUrl 与 model。
func TestValidatePIConfig(t *testing.T) {
	for _, k := range []string{cfgKeyBaseURL, cfgKeyAuthKey, cfgKeyModel} {
		global := piKeys()
		delete(global, k)
		if _, _, err := validatePIConfig(global); err == nil || !strings.Contains(err.Error(), k) {
			t.Fatalf("缺 %s 应报错, got %v", k, err)
		}
	}
	global := piKeys()
	global[cfgKeyBaseURL] = "  http://x.example/v1  " // 值带空白
	b, m, err := validatePIConfig(global)
	if err != nil || b != "http://x.example/v1" || m != "GLM-5.3-Flash" {
		t.Fatalf("齐全时应返回终值: %q %q %v", b, m, err)
	}
}

// TestWritePIModels 内容契约：provider 固定 workflow-tool、apiKey 是 ${AI_AUTH_KEY}
// 插值字面量（密钥不落盘）、幂等跳过、变更重写、不留临时文件。
func TestWritePIModels(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	if err := writePIModels(dir, "http://oneapi.example/v1", "GLM-5.3-Flash", "", nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var mf piModelsFile
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatal(err)
	}
	p, ok := mf.Providers[piProviderID]
	if !ok {
		t.Fatalf("providers 缺 %q: %s", piProviderID, raw)
	}
	var provider piProviderCfg
	if err := json.Unmarshal(p, &provider); err != nil {
		t.Fatal(err)
	}
	if provider.BaseURL != "http://oneapi.example/v1" || provider.API != "openai-completions" {
		t.Fatalf("provider 字段不符: %+v", p)
	}
	if provider.APIKey != "${AI_AUTH_KEY}" {
		t.Fatalf("apiKey 应是插值字面量（密钥不落盘）, got %q", provider.APIKey)
	}
	if len(provider.Models) != 1 || provider.Models[0].ID != "GLM-5.3-Flash" {
		t.Fatalf("models 不符: %+v", provider.Models)
	}
	if provider.Headers != nil {
		t.Fatalf("未配置自定义请求头时不应输出 headers: %+v", provider.Headers)
	}
	if strings.Contains(string(raw), "k-very-secret") {
		t.Fatalf("密钥落盘: %s", raw)
	}

	// 幂等：内容不变跳过（mtime 不动）
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := writePIModels(dir, "http://oneapi.example/v1", "GLM-5.3-Flash", "", nil); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(old) {
		t.Fatalf("内容未变应跳过重写: %v %v", fi, err)
	}

	// 内容变更：重写生效
	if err := writePIModels(dir, "http://other.example/v1", "M2", "", nil); err != nil {
		t.Fatal(err)
	}
	if raw2, _ := os.ReadFile(path); !strings.Contains(string(raw2), "other.example") || !strings.Contains(string(raw2), "M2") {
		t.Fatalf("变更未生效: %s", raw2)
	}

	// 原子写不在 agent 目录留临时文件
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".models.json") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

// TestSetupPI 端到端：bundled 探测、hermetic 目录创建、models.json 落位。
func TestSetupPI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("探测用 unix 执行位语义")
	}
	baseDir := t.TempDir()
	bundled := fakeBin(t, filepath.Join(baseDir, "pi", "pi"))
	t.Setenv("PATH", t.TempDir()) // 隔离 PATH，验证 bundled 路径
	if err := os.MkdirAll(filepath.Join(baseDir, piAgentDirName, "extensions", "subagent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(baseDir, piAgentDirName, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, piAgentDirName, "extensions", "subagent", "index.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, piAgentDirName, "agents", "demo.md"), []byte("---\nname: demo\ndescription: demo\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	piBin, model, agentDir, sessionDir, cleanup, err := setupPI(baseDir, piKeys(), "")
	if err != nil {
		t.Fatal(err)
	}
	if piBin != bundled {
		t.Fatalf("piBin = %q want %q", piBin, bundled)
	}
	if model != "GLM-5.3-Flash" {
		t.Fatalf("model = %q", model)
	}
	if filepath.Dir(agentDir) != filepath.Join(baseDir, piAgentDirName) || sessionDir != filepath.Join(baseDir, piSessionDirName) {
		t.Fatalf("hermetic 目录 = %q / %q", agentDir, sessionDir)
	}
	defer cleanup()
	for _, d := range []string{agentDir, sessionDir} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Fatalf("目录未创建: %s (%v)", d, err)
		}
	}
	if fi, err := os.Stat(sessionDir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("pi 会话目录权限应为 0700: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "models.json")); err != nil {
		t.Fatalf("models.json 未落位: %v", err)
	}
	for _, rel := range []string{
		"extensions/subagent/index.ts",
		"agents/demo.md",
	} {
		if _, err := os.Stat(filepath.Join(agentDir, rel)); err != nil {
			t.Fatalf("运行级 agent 目录未复制 %s: %v", rel, err)
		}
	}

	// 三键缺一：早失败（可执行可解析，轮到键校验），目录都不建
	fresh := t.TempDir()
	fakeBin(t, filepath.Join(fresh, "pi", "pi"))
	bad := piKeys()
	delete(bad, cfgKeyModel)
	if _, _, _, _, _, err := setupPI(fresh, bad, ""); err == nil || !strings.Contains(err.Error(), cfgKeyModel) {
		t.Fatalf("缺键应早失败, got %v", err)
	}
	if fi, err := os.Stat(filepath.Join(fresh, piAgentDirName)); err == nil || fi != nil {
		t.Fatalf("早失败不应建 agent 目录: %v", err)
	}
}

func TestWritePIModelsPreservesOtherProviders(t *testing.T) {
	dir := t.TempDir()
	initial := []byte(`{"version":1,"providers":{"external":{"baseUrl":"https://external.example/v1","api":"openai-completions"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), initial, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writePIModels(dir, "http://127.0.0.1:8000/v1", "main", "", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	var providers map[string]json.RawMessage
	if err := json.Unmarshal(document["providers"], &providers); err != nil {
		t.Fatal(err)
	}
	if _, ok := providers["external"]; !ok {
		t.Fatalf("其他 provider 被覆盖: %s", data)
	}
	if _, ok := document["version"]; !ok {
		t.Fatalf("根字段被覆盖: %s", data)
	}
}

func TestWritePIModelsRemovesClearedSubagent(t *testing.T) {
	dir := t.TempDir()
	const baseURL = "http://127.0.0.1:8000/v1"
	if err := writePIModels(dir, baseURL, "main", "old-sub", nil); err != nil {
		t.Fatal(err)
	}
	if err := writePIModels(dir, baseURL, "main", "", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file piModelsFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var provider piProviderCfg
	if err := json.Unmarshal(file.Providers[piProviderID], &provider); err != nil {
		t.Fatal(err)
	}
	if models := provider.Models; len(models) != 1 || models[0].ID != "main" {
		t.Fatalf("清空后的模型列表 = %+v", models)
	}
}

// TestWritePIModelsPreservesHeaders 重新生成 workflow-tool provider 时带上已有的自定义
// 请求头：值原样透传（${VAR} / !command 留给 pi 在请求时解析），baseUrl 与模型仍以
// 本次运行为准，其他 provider 的 headers 不受影响。
func TestWritePIModelsPreservesHeaders(t *testing.T) {
	dir := t.TempDir()
	initial := `{"providers":{
		"workflow-tool":{"baseUrl":"http://stale.example/v1","headers":{"comate_custom_header":"${DUCC_CUSTOM_HEADER}","X-Probe-Literal":"literal-value","X-Probe-Cmd":"!printf probe"}},
		"external":{"headers":{"X-Other":"keep"}}
	}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"comate_custom_header": "${DUCC_CUSTOM_HEADER}",
		"X-Probe-Literal":      "literal-value",
		"X-Probe-Cmd":          "!printf probe",
	}
	// 两轮换端点与模型重新生成：headers 不丢
	for _, run := range []struct{ baseURL, model string }{
		{"http://oneapi.example/v1", "GLM-5.3-Flash"},
		{"http://other.example/v1", "M2"},
	} {
		if err := writePIModels(dir, run.baseURL, run.model, "", nil); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "models.json"))
		if err != nil {
			t.Fatal(err)
		}
		var file piModelsFile
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		var provider piProviderCfg
		if err := json.Unmarshal(file.Providers[piProviderID], &provider); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(provider.Headers, want) {
			t.Fatalf("headers = %+v, want %+v", provider.Headers, want)
		}
		if provider.BaseURL != run.baseURL || len(provider.Models) != 1 || provider.Models[0].ID != run.model {
			t.Fatalf("baseUrl / models 应以本次运行为准: %+v", provider)
		}
		var external struct {
			Headers map[string]string `json:"headers"`
		}
		if err := json.Unmarshal(file.Providers["external"], &external); err != nil || external.Headers["X-Other"] != "keep" {
			t.Fatalf("其他 provider 的 headers 被改动: %s (%v)", file.Providers["external"], err)
		}
	}
}

// TestWritePIModelsRejectsInvalidHeaders headers 形状不对时早失败并指明位置，而不是静默
// 丢掉请求头——最常见的是把 JSON 对象直接写成请求头的值。
func TestWritePIModelsRejectsInvalidHeaders(t *testing.T) {
	for _, tc := range []struct{ name, headers, wantErr string }{
		{"不是对象", `"comate_custom_header"`, "headers"},
		{"值是对象", `{"comate_custom_header":{"agentId":"ducc:user:demo"}}`, "comate_custom_header"},
		{"值是数字", `{"X-Probe":1}`, "X-Probe"},
		{"值是 null", `{"X-Probe":null}`, "X-Probe"},
		{"请求头名不合法", `{"X Bad":"v"}`, `"X Bad"`},
		// JSON 的 \n 转义解出来是真换行（不是反斜杠加 n）。
		{"值含换行", `{"X-Probe":"a\nb"}`, `"X-Probe"`},
		{"值含中文", `{"X-Probe":"中文"}`, `"X-Probe" 的值含超出 Latin-1`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			initial := `{"providers":{"workflow-tool":{"headers":` + tc.headers + `}}}`
			if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(initial), 0o600); err != nil {
				t.Fatal(err)
			}
			err := writePIModels(dir, "http://oneapi.example/v1", "GLM-5.3-Flash", "", nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("headers %s 应报错并指明 %q, got %v", tc.name, tc.wantErr, err)
			}
		})
	}
}

// TestWritePIModelsWithoutUsableHeaders 现有 provider 里没有可保留的 headers（缺失、
// null、空对象，或 provider 本身不是对象）时照旧整体生成，不输出 headers 键。
func TestWritePIModelsWithoutUsableHeaders(t *testing.T) {
	for name, providers := range map[string]string{
		"没有该 provider":    `{"other":{}}`,
		"provider 为 null": `{"workflow-tool":null}`,
		"provider 非对象":    `{"workflow-tool":"stale"}`,
		"无 headers":       `{"workflow-tool":{"baseUrl":"http://stale.example/v1"}}`,
		"headers 为 null":  `{"workflow-tool":{"headers":null}}`,
		"headers 为空对象":    `{"workflow-tool":{"headers":{}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(`{"providers":`+providers+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := writePIModels(dir, "http://oneapi.example/v1", "GLM-5.3-Flash", "", nil); err != nil {
				t.Fatalf("没有可保留的 headers 时不应报错: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "models.json"))
			if err != nil {
				t.Fatal(err)
			}
			var file piModelsFile
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(file.Providers[piProviderID]), `"headers"`) {
				t.Fatalf("不应输出 headers 键: %s", file.Providers[piProviderID])
			}
		})
	}
}

// TestSetupPIInjectsSourceHeaders 完整链路：资源源 pi-agent/models.json 里的 headers 经
// 复制 + 重新生成落到本次运行的快照里，资源源文件本身不被改写。
func TestSetupPIInjectsSourceHeaders(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	source := filepath.Join(baseDir, piAgentDirName, "models.json")
	initial := `{"providers":{"workflow-tool":{"baseUrl":"http://stale.example/v1","headers":{"comate_custom_header":"${DUCC_CUSTOM_HEADER}"}}}}`
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, agentDir, _, cleanup, err := setupPI(baseDir, global, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	data, err := os.ReadFile(filepath.Join(agentDir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file piModelsFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var provider piProviderCfg
	if err := json.Unmarshal(file.Providers[piProviderID], &provider); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"comate_custom_header": "${DUCC_CUSTOM_HEADER}"}
	if !reflect.DeepEqual(provider.Headers, want) {
		t.Fatalf("运行快照的 headers = %+v, want %+v", provider.Headers, want)
	}
	if provider.BaseURL != global[cfgKeyBaseURL] || len(provider.Models) != 1 || provider.Models[0].ID != global[cfgKeyModel] {
		t.Fatalf("其余字段应以本次运行的配置为准: %+v", provider)
	}
	if cur, err := os.ReadFile(source); err != nil || string(cur) != initial {
		t.Fatalf("资源源 models.json 不应被改写: %v", err)
	}
}

// providerHeaders 读出 dir/models.json 里 workflow-tool provider 的 headers。
func providerHeaders(t *testing.T, dir string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file piModelsFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	var provider piProviderCfg
	if err := json.Unmarshal(file.Providers[piProviderID], &provider); err != nil {
		t.Fatal(err)
	}
	return provider.Headers
}

// TestParsePIHeaders 表驱动：config.yaml AI_HEADERS 的解析——JSON 形状、各类值怎么
// 转成写入 models.json 的文本、哪些写法直接报错。
func TestParsePIHeaders(t *testing.T) {
	t.Run("合法", func(t *testing.T) {
		for name, tc := range map[string]struct {
			raw  string
			want map[string]string
		}{
			"未配置":  {raw: "", want: nil},
			"只有空白": {raw: " \t\n", want: nil},
			"空对象":  {raw: ` {} `, want: nil},
			"多个请求头，字符串值原样": {
				raw: `{"comate_custom_header":"${DUCC_CUSTOM_HEADER}","X-Literal":"a b","X-Cmd":"!security find-generic-password -s x -w"}`,
				want: map[string]string{
					"comate_custom_header": "${DUCC_CUSTOM_HEADER}",
					"X-Literal":            "a b",
					"X-Cmd":                "!security find-generic-password -s x -w",
				},
			},
			"对象值压成 JSON 文本": {
				raw: `{ "comate_custom_header" : { "agentId" : "ducc:user:demo" , "note": "a  b", "n": 1.50 } }`,
				want: map[string]string{
					"comate_custom_header": `{"agentId":"ducc:user:demo","note":"a  b","n":1.50}`,
				},
			},
			"数组 / 数字 / 布尔值": {
				raw:  `{"X-Num":1.50,"X-Bool":false,"X-Arr":["a", "b"]}`,
				want: map[string]string{"X-Num": "1.50", "X-Bool": "false", "X-Arr": `["a","b"]`},
			},
			"字符串里的转义按 JSON 解": {
				raw:  `{"X-Esc":"Bearer ${TOKEN}\ttab \"q\" \\ $HOME $$ $!"}`,
				want: map[string]string{"X-Esc": "Bearer ${TOKEN}\ttab \"q\" \\ $HOME $$ $!"},
			},
			"多行 JSON（YAML 块标量）": {
				raw: "{\n  \"comate_custom_header\": {\n    \"agentId\": \"ducc:user:demo\"\n  }\n}\n",
				want: map[string]string{
					"comate_custom_header": `{"agentId":"ducc:user:demo"}`,
				},
			},
			"多行命令": {
				raw:  `{"X-Cmd":"!echo a\necho b"}`,
				want: map[string]string{"X-Cmd": "!echo a\necho b"},
			},
			"Latin-1 范围内的非 ASCII 字符": {
				raw:  `{"X-Latin1":"café ÿ"}`,
				want: map[string]string{"X-Latin1": "café ÿ"},
			},
			"命令文本不受请求头值的字符限制": {
				raw:  `{"X-Cmd":"!printf 中文"}`,
				want: map[string]string{"X-Cmd": "!printf 中文"},
			},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := parsePIHeaders(tc.raw)
				if err != nil {
					t.Fatalf("不应报错: %v", err)
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("headers = %+v, want %+v", got, tc.want)
				}
			})
		}
	})

	t.Run("报错", func(t *testing.T) {
		for name, tc := range map[string]struct{ raw, wantErr string }{
			"不是 JSON":         {raw: `comate_custom_header=x`, wantErr: "必须是 JSON 对象"},
			"按 YAML 的写法写键名":   {raw: `{comate_custom_header: x}`, wantErr: "必须是 JSON 对象"},
			"是数组":             {raw: `["comate_custom_header"]`, wantErr: "必须是 JSON 对象"},
			"尾随逗号":            {raw: `{"X-A":"1",}`, wantErr: "必须是 JSON 对象"},
			"值是 null":         {raw: `{"X-A":null}`, wantErr: `请求头 "X-A" 不能是 null`},
			"请求头名为空":          {raw: `{"":"v"}`, wantErr: `请求头 "" 请求头名不合法`},
			"请求头名带空格":         {raw: `{"X Y":"v"}`, wantErr: `请求头 "X Y" 请求头名不合法`},
			"请求头名含中文":         {raw: `{"请求头":"v"}`, wantErr: `请求头 "请求头" 请求头名不合法`},
			"值含换行":            {raw: `{"X-A":"a\nb"}`, wantErr: `请求头 "X-A" 的值含换行`},
			"值含 NUL":          {raw: `{"X-A":"a\u0000b"}`, wantErr: `请求头 "X-A" 的值含换行或 NUL`},
			"仅大小写不同":          {raw: `{"X-A":"1","x-a":"2"}`, wantErr: `请求头 "x-a" 与 "X-A" 仅大小写不同`},
			"值含中文":            {raw: `{"X-A":"中文值"}`, wantErr: `请求头 "X-A" 的值含超出 Latin-1 范围的字符（'中'）`},
			"值里混着一个":          {raw: `{"X-A":"a\u0100b"}`, wantErr: `请求头 "X-A" 的值含超出 Latin-1 范围的字符`},
			"对象值压成 JSON 后含中文": {raw: `{"X-A":{"note":"中文"}}`, wantErr: `请求头 "X-A" 的值含超出 Latin-1 范围的字符`},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := parsePIHeaders(tc.raw)
				if err == nil || !strings.Contains(err.Error(), "config.yaml AI_HEADERS ") || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("应报错并指明 %q, got %v", tc.wantErr, err)
				}
				if got != nil {
					t.Fatalf("报错时不应返回请求头: %+v", got)
				}
			})
		}
	})

	// 多个请求头都有问题时，报出来的那一个不随 map 遍历顺序漂移。
	for i := 0; i < 16; i++ {
		_, err := parsePIHeaders(`{"Z Bad":"1","A Bad":"2","M Bad":"3"}`)
		if err == nil || !strings.Contains(err.Error(), `请求头 "A Bad"`) {
			t.Fatalf("应报名字排序最前的问题请求头, got %v", err)
		}
	}
}

// TestPIHeaderProblemHeaderValue 请求头值的字符边界与 pi 底层一致：Latin-1 范围内的
// 字符（é、ÿ）pi 能发；超出的（U+0100 起，含中文、emoji）pi 要到请求时才报
// Header has invalid value、请求根本不发，所以在这里提前报错并指出是哪个字符。
// !command 的文本是命令不是请求头值，不受限。
func TestPIHeaderProblemHeaderValue(t *testing.T) {
	for name, tc := range map[string]struct{ value, wantProblem string }{
		"ASCII":          {"Bearer abc def", ""},
		"Latin-1 上界以内":   {"café ÿ", ""},
		"刚好超出":           {"a\u0100b", "超出 Latin-1"},
		"中文":             {"中文值", "超出 Latin-1"},
		"emoji":          {"\U0001F600", "超出 Latin-1"},
		"JSON 里的孤立代理项":   {"\uFFFD", "超出 Latin-1"},
		"回车":             {"a\rb", "换行或 NUL"},
		"!command 文本不受限": {"!printf 中文", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := piHeaderProblem("X-Probe", tc.value); !strings.Contains(got, tc.wantProblem) {
				t.Fatalf("piHeaderProblem(%q) = %q, 应含 %q", tc.value, got, tc.wantProblem)
			}
		})
	}
	if got := piHeaderProblem("X-Probe", "ab中cd"); !strings.Contains(got, "'中'") {
		t.Fatalf("报错应指出是哪个字符: %q", got)
	}
	if got := piHeaderProblem("X Bad", "中文"); !strings.Contains(got, "请求头名不合法") {
		t.Fatalf("名字的问题先报: %q", got)
	}
}

// TestWritePIModelsMergesConfiguredHeaders config.yaml AI_HEADERS 与资源源 models.json
// 的 headers 合并：同名（不分大小写）以 AI_HEADERS 为准，其余保留，新增的追加；没有
// 资源源时 AI_HEADERS 独自成为 headers。
func TestWritePIModelsMergesConfiguredHeaders(t *testing.T) {
	dir := t.TempDir()
	initial := `{"providers":{"workflow-tool":{"baseUrl":"http://stale.example/v1","headers":{"comate_custom_header":"${DUCC_CUSTOM_HEADER}","X-Keep":"kept","X-Case":"from-models-json"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	configured := map[string]string{
		"comate_custom_header": `{"agentId":"ducc:user:demo"}`,
		"x-case":               "from-config",
		"X-New":                "${X_NEW}",
	}
	if err := writePIModels(dir, "http://oneapi.example/v1", "GLM-5.3-Flash", "", configured); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"comate_custom_header": `{"agentId":"ducc:user:demo"}`,
		"X-Keep":               "kept",
		"x-case":               "from-config",
		"X-New":                "${X_NEW}",
	}
	if got := providerHeaders(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %+v, want %+v", got, want)
	}

	fresh := t.TempDir()
	if err := writePIModels(fresh, "http://oneapi.example/v1", "GLM-5.3-Flash", "", configured); err != nil {
		t.Fatal(err)
	}
	if got := providerHeaders(t, fresh); !reflect.DeepEqual(got, configured) {
		t.Fatalf("没有资源源时 headers = %+v, want %+v", got, configured)
	}
}

// TestSetupPIConfiguredHeadersOverrideSource 完整链路：config.yaml AI_HEADERS 经
// setupPI 落进本次运行的快照，覆盖资源源 models.json 的同名请求头；资源源文件本身
// 不被改写。
func TestSetupPIConfiguredHeadersOverrideSource(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	global[cfgKeyHeaders] = `{"comate_custom_header":{"agentId":"ducc:user:demo","source":"ducc"},"X-From-Config":"${CONFIG_ONLY}"}`
	source := filepath.Join(baseDir, piAgentDirName, "models.json")
	initial := `{"providers":{"workflow-tool":{"headers":{"comate_custom_header":"${DUCC_CUSTOM_HEADER}","X-From-Models":"keep"}}}}`
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, agentDir, _, cleanup, err := setupPI(baseDir, global, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	want := map[string]string{
		"comate_custom_header": `{"agentId":"ducc:user:demo","source":"ducc"}`,
		"X-From-Config":        "${CONFIG_ONLY}",
		"X-From-Models":        "keep",
	}
	if got := providerHeaders(t, agentDir); !reflect.DeepEqual(got, want) {
		t.Fatalf("运行快照的 headers = %+v, want %+v", got, want)
	}
	if cur, err := os.ReadFile(source); err != nil || string(cur) != initial {
		t.Fatalf("资源源 models.json 不应被改写: %v", err)
	}
}

// TestSetupPIFailsOnInvalidConfiguredHeaders AI_HEADERS 写错：构造早失败并指明键，
// 连 agent 根目录都不建。
func TestSetupPIFailsOnInvalidConfiguredHeaders(t *testing.T) {
	for name, raw := range map[string]string{
		"不是 JSON": `{"comate_custom_header": x}`,
		"值是 null": `{"X-A":null}`,
		"请求头名不合法": `{"X Y":"v"}`,
		"值含中文":    `{"X-A":"中文值"}`,
	} {
		t.Run(name, func(t *testing.T) {
			baseDir := t.TempDir()
			global := piGlobal(t, baseDir, "")
			global[cfgKeyHeaders] = raw
			_, _, _, _, _, err := setupPI(baseDir, global, "")
			if err == nil || !strings.Contains(err.Error(), cfgKeyHeaders) {
				t.Fatalf("AI_HEADERS 写错应早失败并指明键, got %v", err)
			}
			if fi, err := os.Stat(filepath.Join(baseDir, piAgentDirName)); err == nil || fi != nil {
				t.Fatalf("早失败不应建 agent 目录: %v", err)
			}
		})
	}
}

// TestSetupPIFailsOnInvalidSourceHeaders 资源源里的 headers 形状不对：构造早失败并指明
// 请求头，运行目录不残留。
func TestSetupPIFailsOnInvalidSourceHeaders(t *testing.T) {
	baseDir := t.TempDir()
	global := piGlobal(t, baseDir, "")
	source := filepath.Join(baseDir, piAgentDirName, "models.json")
	initial := `{"providers":{"workflow-tool":{"headers":{"comate_custom_header":{"agentId":"ducc:user:demo"}}}}}`
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, _, _, _, err := setupPI(baseDir, global, "")
	if err == nil || !strings.Contains(err.Error(), "comate_custom_header") {
		t.Fatalf("headers 形状不对应早失败并指明请求头, got %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(baseDir, piAgentDirName))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".run-") {
			t.Fatalf("早失败不应残留运行目录: %s", e.Name())
		}
	}
}
