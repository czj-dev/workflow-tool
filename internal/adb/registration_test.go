package adb_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"workflow-tool/internal/adb"

	// 触发各域 init() 自登记。与 main.go 的 blank import 对称。
	_ "workflow-tool/internal/adb/file"
	_ "workflow-tool/internal/adb/foreground"
	_ "workflow-tool/internal/adb/input"
	_ "workflow-tool/internal/adb/interact"
	_ "workflow-tool/internal/adb/logcat"
	_ "workflow-tool/internal/adb/package"
	_ "workflow-tool/internal/adb/scrcpy"
	_ "workflow-tool/internal/adb/screen"
)

// TestOperationsRegistered 确认各域子包的 init() 都跑过、operation 表非空、
// 且关键 operation 名都在（若有重名会在启动时 panic，此测试根本跑不到）。
func TestOperationsRegistered(t *testing.T) {
	ops := adb.RegisteredOperations()
	if len(ops) < 41 {
		t.Fatalf("expected at least 41 registered operations, got %d: %v", len(ops), ops)
	}

	want := []string{
		// package (9)
		"install-package", "uninstall-package", "list-packages",
		"enable-package", "disable-package", "clear-data",
		"force-stop", "pull-apk", "package-details",
		// logcat (2)
		"logcat-stream", "logcat-batch",
		// file (10)
		"push", "pull", "push-multiple", "pull-multiple",
		"list-files", "mkdir", "delete", "rename",
		"directory-size", "storage-info",
		// scrcpy (6)
		"scrcpy-start", "scrcpy-record-start", "scrcpy-record-stop",
		"clipboard-set", "clipboard-get", "screenshot",
		// foreground (1)
		"foreground-info",
		// input (1)
		"input-text",
		// screen (2)
		"read-screen", "find-elements",
		// interact (10)
		"tap", "tap-text", "swipe", "scroll", "press-key", "launch-app",
		"wait-for-text", "wait-for-app", "wait-stable", "scroll-until",
	}
	set := make(map[string]bool, len(ops))
	for _, op := range ops {
		set[op] = true
	}
	for _, w := range want {
		if !set[w] {
			t.Errorf("operation %q not registered", w)
		}
	}
}

// 域子包靠 main.go 的 blank import 触发 init() 自登记。上面的测试自己 import 了各域，
// main.go 漏掉一个它照样全绿，而二进制里对应的动作卡会报「未知 adb operation」。
// 所以直接对着 main.go 的源码核对：凡源码里调用 adb.RegisterOperation 的子包，
// 都必须在 main.go 的 blank import 列表里。
func TestMainImportsEveryDomain(t *testing.T) {
	for domain := range registeringDomains(t) {
		if !mainBlankImports(t)[domain] {
			t.Errorf("main.go 未 blank import %s：它的 operation 不会登记进二进制", domain)
		}
	}
}

// mainBlankImports 取 main.go 里 blank import 的包路径。
func mainBlankImports(t *testing.T) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", "main.go"), nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	imported := map[string]bool{}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if spec.Name != nil && spec.Name.Name == "_" {
			imported[path] = true
		}
	}
	return imported
}

// registeringDomains 扫出 internal/adb 下源码里调用了 adb.RegisterOperation 的子包。
func registeringDomains(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	domains := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		sources, err := filepath.Glob(filepath.Join(entry.Name(), "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("adb.RegisterOperation(")) {
				domains["workflow-tool/internal/adb/"+entry.Name()] = true
			}
		}
	}
	if len(domains) == 0 {
		t.Fatal("没有扫到任何自登记的域子包，扫描逻辑失效")
	}
	return domains
}
