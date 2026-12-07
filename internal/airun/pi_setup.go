// pi_setup.go 完成 pi 侧初始化（设计 §1，阶段 0 spike 用真实端点验证后移植）：
// 可执行解析、三键校验（auth 合并后的生效 config）、hermetic 目录创建与 models.json 原子写。
// 密钥不落盘：models.json 的 apiKey 字段写 pi 官方的 ${AI_AUTH_KEY} 环境插值，
// 请求时从 pi 子进程 env 解析（pi models.md 文档化机制）；子进程 env 由 Build 的
// envInputs 透传 AI_AUTH_KEY，父进程自身 env 无此键。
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
// （config.yaml 退居回退），AI_PI_BIN 仍属 config.yaml；AI_CLI 已删除（残留只警告）。
const (
	cfgKeyBaseURL   = "AI_BASE_URL"
	cfgKeyAuthKey   = "AI_AUTH_KEY"
	cfgKeyModel     = "AI_MODEL"
	cfgKeyPiBin     = "AI_PI_BIN"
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

// setupPI 是 Build 的 pi 初始化入口：解析可执行 → 校验三键 → 建本次运行专属
// hermetic 目录 → 复制扩展和代理定义 → 写 models.json。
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
	if err := writePIModels(agentDir, baseURL, model, subagentID); err != nil {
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
	BaseURL string            `json:"baseUrl"` // 需含 /v1，pi 追加 /chat/completions
	API     string            `json:"api"`     // OpenAI 兼容端点用 completions 协议
	APIKey  string            `json:"apiKey"`  // ${AI_AUTH_KEY} 插值字面量，磁盘不落密钥
	Models  []piProviderModel `json:"models"`
}

type piProviderModel struct {
	ID string `json:"id"`
}

// writePIModels 把 provider 配置原子写进 agentDir/models.json（临时文件 + rename）。
// 内容不变时跳过——并发 Build 同内容 last-write-wins 无害。
func writePIModels(agentDir, baseURL, model, subagentID string) error {
	models := []piProviderModel{{ID: model}}
	if subagentID != "" && subagentID != model {
		models = append(models, piProviderModel{ID: subagentID})
	}
	provider, err := json.Marshal(piProviderCfg{
		BaseURL: baseURL,
		API:     "openai-completions",
		APIKey:  "${" + cfgKeyAuthKey + "}",
		Models:  models,
	})
	if err != nil {
		return err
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
