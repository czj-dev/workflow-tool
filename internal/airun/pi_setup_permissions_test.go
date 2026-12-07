package airun

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSetupPITightensExistingSessionDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不支持 Unix 目录权限位")
	}
	dir := t.TempDir()
	global := piGlobal(t, dir, "")
	sessions := filepath.Join(dir, piSessionDirName)
	if err := os.Mkdir(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sessions, "existing.jsonl")
	if err := os.WriteFile(path, []byte("existing session"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, _, _, cleanup, err := setupPI(dir, global, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	if fi, err := os.Stat(sessions); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("已有会话目录也应收紧为 0700: %v (%v)", fi, err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "existing session" {
		t.Fatalf("收紧权限不应改动已有会话: %q (%v)", raw, err)
	}
}

func TestSetupPICleansAgentDirectoryWhenSessionCreationFails(t *testing.T) {
	dir := t.TempDir()
	global := piGlobal(t, dir, "")
	if err := os.WriteFile(filepath.Join(dir, piSessionDirName), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, _, _, _, err := setupPI(dir, global, ""); err == nil || !strings.Contains(err.Error(), "会话目录") {
		t.Fatalf("会话目录创建失败应返回明确错误: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, piAgentDirName))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".run-") {
			t.Fatalf("失败后不应残留运行目录: %s", entry.Name())
		}
	}
}
