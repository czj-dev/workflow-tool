// pi_setup.go 完成 pi 侧初始化（设计 §1，阶段 0 spike 用真实端点验证后移植）：
// 可执行解析、三键校验（auth 合并后的生效 config）、hermetic 目录创建与 models.json 原子写。
// 密钥不落盘：models.json 的 apiKey 字段写 pi 官方的 ${AI_AUTH_KEY} 环境插值，
// 请求时从 pi 子进程 env 解析（pi models.md 文档化机制）；子进程 env 由 Build 的
// envInputs 透传 AI_AUTH_KEY，父进程自身 env 无此键。
// provider 的字段每次运行重新生成，只有自定义请求头 headers 例外，有两个来源：
// 资源源 models.json 里已有的（existingPIHeaders）与 config.yaml AI_HEADERS 指定的
// （parsePIHeaders），同名以后者为准（mergePIHeaders）。两处的值都原样写入 models.json，
// 由 pi 在请求时解析。
package airun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"workflow-tool/internal/registry"
)

func subagentModelRef(raw string) (selector, registrationID string, err error) {
	model, err := registry.NormalizeSubagentModel(raw)
	if err != nil || model == "" {
		return "", "", err
	}
	provider, id, qualified := strings.Cut(model, "/")
	if !qualified {
		return piProviderID + "/" + model, model, nil
	}
	if provider == piProviderID {
		return model, id, nil
	}
	return model, "", nil
}

// piProviderID 是 models.json 里固定的自定义 provider 名，--model argv 的
// workflow-tool/<model> 前缀与之对应（runner 侧的 piProviderPrefix）。
const piProviderID = "workflow-tool"

// pi 相关键（config.yaml 与 auth.json 共用一套键名词汇表）：三键正源为 auth.json
// （config.yaml 退居回退），AI_PI_BIN 与 AI_HEADERS 仍属 config.yaml；AI_CLI 已删除
// （残留只警告）。
const (
	cfgKeyBaseURL   = "AI_BASE_URL"
	cfgKeyAuthKey   = "AI_AUTH_KEY"
	cfgKeyModel     = "AI_MODEL"
	cfgKeyPiBin     = "AI_PI_BIN"
	cfgKeyHeaders   = "AI_HEADERS"
	cfgKeyLegacyCLI = "AI_CLI"
)

// pi hermetic 目录名（挂在应用目录下）：每次运行使用 pi-agent/.run-* 下的
// 独立 agent 目录，避免并发运行互相覆盖 models.json。会话目录仍固定，供 resume 续接。
const (
	piAgentDirName   = "pi-agent"
	piSessionDirName = "pi-sessions"
)

// piPaths 返回本次运行专属的 agent 目录与共享会话目录。
func piPaths(baseDir string) (agentDir, sessionDir string, cleanup func(), err error) {
	agentRoot := filepath.Join(baseDir, piAgentDirName)
	if err := os.MkdirAll(agentRoot, 0o755); err != nil {
		return "", "", nil, fmt.Errorf("创建 pi agent 根目录失败: %w", err)
	}
	agentDir, err = os.MkdirTemp(agentRoot, ".run-*")
	if err != nil {
		return "", "", nil, fmt.Errorf("创建 pi 运行目录失败: %w", err)
	}
	cleanup = func() {
		_ = os.RemoveAll(agentDir)
	}
	return agentDir, filepath.Join(baseDir, piSessionDirName), cleanup, nil
}

// setupPI 是 Build 的 pi 初始化入口：解析可执行 → 校验三键 → 解析自定义请求头 →
// 建本次运行专属 hermetic 目录 → 复制扩展和代理定义 → 写 models.json。
func setupPI(baseDir string, global map[string]string, subagentID string) (piBin, model, agentDir, sessionDir string, cleanup func(), err error) {
	piBin, err = resolvePiBin(global, baseDir)
	if err != nil {
		return "", "", "", "", nil, err
	}
	var baseURL string
	baseURL, model, err = validatePIConfig(global)
	if err != nil {
		return "", "", "", "", nil, err
	}
	// AI_HEADERS 写错了在建任何目录之前报出：配置错误不该留下运行目录。
	headers, err := parsePIHeaders(global[cfgKeyHeaders])
	if err != nil {
		return "", "", "", "", nil, err
	}
	agentDir, sessionDir, cleanup, err = piPaths(baseDir)
	if err != nil {
		return "", "", "", "", nil, err
	}
	failed := true
	defer func(cleanup func()) {
		if failed {
			cleanup()
		}
	}(cleanup)
	if err := copyPIAssets(filepath.Join(baseDir, piAgentDirName), agentDir); err != nil {
		return "", "", "", "", nil, fmt.Errorf("复制 pi agent 资源失败: %w", err)
	}
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		return "", "", "", "", nil, fmt.Errorf("创建 pi 会话目录失败: %w", err)
	}
	if err := os.Chmod(sessionDir, 0o700); err != nil {
		return "", "", "", "", nil, fmt.Errorf("设置 pi 会话目录权限失败: %w", err)
	}
	if err := writePIModels(agentDir, baseURL, model, subagentID, headers); err != nil {
		return "", "", "", "", nil, fmt.Errorf("写 pi models.json 失败: %w", err)
	}
	failed = false
	return piBin, model, agentDir, sessionDir, cleanup, nil
}

// resolvePiBin 按优先级解析 pi 可执行路径：config.yaml AI_PI_BIN（显式路径）>
// <BaseDir>/pi/pi（未来随包分发的解压位置，Windows 探 pi\pi.exe）> PATH 上的 pi。
// AI_PI_BIN 显式写了却指向不存在的文件时早失败——配置显式声明的就该是对的。
func resolvePiBin(global map[string]string, baseDir string) (string, error) {
	if p := strings.TrimSpace(global[cfgKeyPiBin]); p != "" {
		if !isExecutableFile(p) {
			return "", fmt.Errorf("config.yaml %s 指向的 pi 不存在或不可执行: %s", cfgKeyPiBin, p)
		}
		return p, nil
	}
	if p := filepath.Join(baseDir, "pi", piExeName()); isExecutableFile(p) {
		return p, nil
	}
	if p, err := exec.LookPath("pi"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("未找到 pi 可执行文件：请在 config.yaml 配置 %s，或把 pi 解压到 %s，或装进 PATH",
		cfgKeyPiBin, filepath.Join(baseDir, "pi"))
}

// piExeName 是 pi 二进制文件名（Windows 带扩展名）。
func piExeName() string {
	if runtime.GOOS == "windows" {
		return "pi.exe"
	}
	return "pi"
}

// isExecutableFile 报告 path 是存在且（unix 下）带执行位的普通文件。
func isExecutableFile(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return fi.Mode().Perm()&0o111 != 0
}

// validatePIConfig 校验 hermetic 运行必需的三键并返回 baseUrl 与 model。
// 缺任一即早失败：hermetic 设计下没有它们 pi 必然无模型可用，早失败优于流内报错。
// AI_BASE_URL 语义需含 /v1（pi 向其追加 /chat/completions，缺省会命中网关控制台
// HTML——阶段 0 实测）；此处不强制，由用户保证。
func validatePIConfig(global map[string]string) (baseURL, model string, err error) {
	var missing []string
	for _, k := range []string{cfgKeyBaseURL, cfgKeyAuthKey, cfgKeyModel} {
		if strings.TrimSpace(global[k]) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return "", "", fmt.Errorf("Agent 配置（auth.json，config.yaml 回退）缺少 pi 必需键: %s（%s / %s / %s 三键齐全才能运行 AI 任务）",
			strings.Join(missing, ", "), cfgKeyBaseURL, cfgKeyAuthKey, cfgKeyModel)
	}
	return strings.TrimSpace(global[cfgKeyBaseURL]), strings.TrimSpace(global[cfgKeyModel]), nil
}

func copyPIAssets(sourceDir, targetDir string) error {
	for _, name := range []string{"extensions", "agents", "models.json"} {
		sourcePath := filepath.Join(sourceDir, name)
		if _, err := os.Stat(sourcePath); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if err := copyPIPath(sourcePath, filepath.Join(targetDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func copyPIPath(sourcePath, targetPath string) error {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyPIFile(sourcePath, targetPath, info.Mode())
	}
	if err := os.MkdirAll(targetPath, info.Mode().Perm()); err != nil {
		return err
	}
	return filepath.WalkDir(sourcePath, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(sourcePath, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		destination := filepath.Join(targetPath, relative)
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return os.MkdirAll(destination, info.Mode().Perm())
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		fileInfo, err := entry.Info()
		if err != nil {
			return err
		}
		return copyPIFile(path, destination, fileInfo.Mode())
	})
}

func copyPIFile(sourcePath, targetPath string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(targetPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// ---- models.json ----

type piModelsFile struct {
	Providers map[string]json.RawMessage `json:"providers"`
}

type piProviderCfg struct {
	BaseURL string            `json:"baseUrl"`           // 需含 /v1，pi 追加 /chat/completions
	API     string            `json:"api"`               // OpenAI 兼容端点用 completions 协议
	APIKey  string            `json:"apiKey"`            // ${AI_AUTH_KEY} 插值字面量，磁盘不落密钥
	Headers map[string]string `json:"headers,omitempty"` // 自定义请求头，见 mergePIHeaders
	Models  []piProviderModel `json:"models"`
}

type piProviderModel struct {
	ID string `json:"id"`
}

// writePIModels 把 provider 配置原子写进 agentDir/models.json（临时文件 + rename）。
// 内容不变时跳过——并发 Build 同内容 last-write-wins 无害。
// headers 是 config.yaml AI_HEADERS 指定的自定义请求头（nil 表示未配置），与现有
// models.json 里已有的合并后写入，见 mergePIHeaders。
func writePIModels(agentDir, baseURL, model, subagentID string, headers map[string]string) error {
	models := []piProviderModel{{ID: model}}
	if subagentID != "" && subagentID != model {
		models = append(models, piProviderModel{ID: subagentID})
	}

	dst := filepath.Join(agentDir, "models.json")
	document := map[string]json.RawMessage{}
	if existing, err := os.ReadFile(dst); err == nil {
		if err := json.Unmarshal(existing, &document); err != nil {
			return fmt.Errorf("解析现有 models.json: %w", err)
		}
	}
	providers := map[string]json.RawMessage{}
	if raw, ok := document["providers"]; ok {
		if err := json.Unmarshal(raw, &providers); err != nil {
			return fmt.Errorf("解析 models.json providers: %w", err)
		}
	}
	// 现有 workflow-tool provider 里只有 headers 是用户配置，重新生成时带上；
	// 其余字段一律以本次运行的生效配置为准。
	preserved, err := existingPIHeaders(providers[piProviderID])
	if err != nil {
		return err
	}
	provider, err := json.Marshal(piProviderCfg{
		BaseURL: baseURL,
		API:     "openai-completions",
		APIKey:  "${" + cfgKeyAuthKey + "}",
		Headers: mergePIHeaders(preserved, headers),
		Models:  models,
	})
	if err != nil {
		return err
	}
	providers[piProviderID] = provider
	document["providers"], err = json.Marshal(providers)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	if cur, err := os.ReadFile(dst); err == nil && bytes.Equal(cur, data) {
		return nil
	}
	tmp, err := os.CreateTemp(agentDir, ".models.json.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// existingPIHeaders 取出现有 workflow-tool provider 里用户配置的自定义请求头。
//
// 值原样透传，按 pi 的规则在请求时解析（字面量 / ${VAR} 取子进程环境变量 /
// !command），需要保密或随时变化的值因此不必落盘。形状不对直接报错——静默丢弃会
// 让人以为请求头已经发出去了。现有 provider 缺失或不是对象时没有可保留的配置，
// 返回 nil，照旧整体生成。
func existingPIHeaders(raw json.RawMessage) (map[string]string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, nil
	}
	rawHeaders, ok := fields["headers"]
	if !ok {
		return nil, nil
	}
	var values map[string]any
	if err := json.Unmarshal(rawHeaders, &values); err != nil {
		return nil, fmt.Errorf("解析 models.json providers.%s.headers: %w", piProviderID, err)
	}
	headers := make(map[string]string, len(values))
	for name, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("models.json providers.%s.headers 的 %q 必须是字符串（值本身是 JSON 时先序列化成字符串；或改用 config.yaml 的 %s，那里可以直接写对象）",
				piProviderID, name, cfgKeyHeaders)
		}
		if problem := piHeaderProblem(name, text); problem != "" {
			return nil, fmt.Errorf("models.json providers.%s.headers 的请求头 %q %s", piProviderID, name, problem)
		}
		headers[name] = text
	}
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}

// ---- 自定义请求头的合并与 config.yaml AI_HEADERS ----

// mergePIHeaders 合出写入 models.json 的自定义请求头：preserved 是资源源 models.json
// 里已有的，configured 是 config.yaml AI_HEADERS 指定的，同名不分大小写以 configured
// 为准——HTTP 请求头名本就不区分大小写，两份都留着的话 pi 会把它们并成一个
// "a, b" 值发出去，而不是覆盖。没有请求头时返回 nil（不输出 headers 键）。
func mergePIHeaders(preserved, configured map[string]string) map[string]string {
	if len(preserved) == 0 && len(configured) == 0 {
		return nil
	}
	merged := make(map[string]string, len(preserved)+len(configured))
	for name, value := range configured {
		merged[name] = value
	}
	for name, value := range preserved {
		if _, overridden := lookupPIHeader(configured, name); !overridden {
			merged[name] = value
		}
	}
	return merged
}

// lookupPIHeader 按请求头名不分大小写的规则在 headers 里找 name。
func lookupPIHeader(headers map[string]string, name string) (string, bool) {
	for key, value := range headers {
		if strings.EqualFold(key, name) {
			return value, true
		}
	}
	return "", false
}

// parsePIHeaders 解析 config.yaml 的 AI_HEADERS：一个 JSON 对象，请求头名 → 值，
// 名字和值都由配置自己指定（config.yaml 是扁平的键值表，所以整段写成一个字符串）。
//
// 值是 JSON 字符串时取出内容原样使用，按 pi 的规则在请求时解析，写法与资源源
// models.json 的 headers 相同：字面量；${VAR} 取子进程环境变量（可以内嵌在一段
// 文本里）；!command 执行命令取输出。是对象、数组、数字、布尔时压成 JSON 文本当
// 值——comate_custom_header 这种值本身是 JSON 的请求头可以直接写对象，不必再借道
// 环境变量。形状不对直接报错（与 existingPIHeaders 同理），没配置、只有空白或为空
// 对象时返回 nil。
func parsePIHeaders(raw string) (map[string]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return nil, fmt.Errorf("config.yaml %s 必须是 JSON 对象（请求头名 → 值）: %w", cfgKeyHeaders, err)
	}
	if len(fields) == 0 {
		return nil, nil
	}
	// 按名字排序再校验：多个请求头都有问题时，报出来的那一个不随 map 遍历顺序漂移。
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	headers := make(map[string]string, len(fields))
	for i, name := range names {
		rawValue := bytes.TrimSpace(fields[name])
		if bytes.Equal(rawValue, []byte("null")) {
			return nil, fmt.Errorf("config.yaml %s 的请求头 %q 不能是 null", cfgKeyHeaders, name)
		}
		value := piHeaderText(rawValue)
		if problem := piHeaderProblem(name, value); problem != "" {
			return nil, fmt.Errorf("config.yaml %s 的请求头 %q %s", cfgKeyHeaders, name, problem)
		}
		// 名字已排序，前面处理过的都在 names[:i] 里。
		for _, seen := range names[:i] {
			if strings.EqualFold(seen, name) {
				return nil, fmt.Errorf("config.yaml %s 的请求头 %q 与 %q 仅大小写不同（请求头名不区分大小写）", cfgKeyHeaders, name, seen)
			}
		}
		headers[name] = value
	}
	return headers, nil
}

// piHeaderText 把 AI_HEADERS 里一个请求头的值转成写入 models.json 的文本（null 由
// 调用方先行排除）：JSON 字符串取出内容，其余类型压成 JSON 文本。
func piHeaderText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) == nil {
		return compact.String()
	}
	return string(raw)
}

// piHeaderProblem 报告一对请求头名 / 值为什么发不出去（合法时返回空串），把 pi 到
// 请求时才会报的错提前到构造时：
//   - 名字须是 HTTP token（RFC 9110）；
//   - 值里不能有换行或 NUL；
//   - 值里的字符须落在 Latin-1 范围内（码点 ≤ U+00FF）：pi 底层的 fetch 按 ByteString
//     校验请求头值，中文、emoji 这类超出范围的字符会让它在请求时报
//     Header '<名>' has invalid value，请求根本不发。范围内的非 ASCII 字符（如 é）
//     能发出去，按 UTF-8 字节发送。
//
// !command 除外：多行脚本是合法的命令，发出去的是它的输出——输出是否合法由 pi 在
// 请求时校验。经 ${VAR} 取到的值同理，这里看不到。
func piHeaderProblem(name, value string) string {
	if !validPIHeaderName(name) {
		return "请求头名不合法（仅允许字母、数字与 !#$%&'*+-.^_`|~）"
	}
	if strings.HasPrefix(value, "!") {
		return ""
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return "的值含换行或 NUL，发不出去"
	}
	for _, r := range value {
		if r > 0xFF {
			return fmt.Sprintf("的值含超出 Latin-1 范围的字符（%q）：HTTP 请求头发不出去，需先编码（如 Base64 或 URL 编码）", r)
		}
	}
	return ""
}

// validPIHeaderName 按 RFC 9110 的 token 规则校验请求头名（pi 底层同样只接受这些
// 字符）。
func validPIHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isHTTPTokenChar(name[i]) {
			return false
		}
	}
	return true
}

func isHTTPTokenChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}
