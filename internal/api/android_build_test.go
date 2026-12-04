package api

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/registry"
)

func TestAndroidBuildRunActionUsesDefaultModuleAndVariant(t *testing.T) {
	// Arrange：加载实际交付的动作，而不是在测试中重新编写脚本。
	svc, dir := newAndroidBuildSvc(t)
	projectDir := filepath.Join(dir, "Android project with spaces")
	if err := os.Mkdir(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	assertAndroidBuildTimeout(t, svc)

	// Act：不传 MODULE、VARIANT 和 BUILD_ARGS。
	if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": projectDir}); err != nil {
		t.Fatal(err)
	}
	got := waitAndroidBuildFinished(t, svc, dir, 1)[0]

	// Assert：构建在所选工程内执行，不带额外 Gradle 参数。
	assertAndroidBuildDefaultCalls(t, dir, projectDir)
	if got.TargetKind != "action" || got.TargetID != "android-build" || got.Origin != "manual" {
		t.Fatalf("unexpected run target/source: %+v", got)
	}
	if got.Status != "succeeded" || got.ExitCode != 0 || got.Reason != "" || got.FinishedAt == "" {
		t.Fatalf("unexpected build outcome: %+v", got)
	}
	if got.Params["PROJECT_DIR"] != projectDir {
		t.Fatalf("project input not recorded verbatim: %+v", got.Params)
	}
	events, err := svc.GetRunEvents(got.ID)
	if err != nil {
		t.Fatal(err)
	}
	hasBuildOutput := false
	for _, event := range events {
		if event.Event == "output" && event.Stream == "stdout" && event.Line == "build-ok" {
			hasBuildOutput = true
		}
	}
	if !hasBuildOutput {
		t.Fatalf("build-ok stdout missing from run log: %+v", events)
	}
}

func TestAndroidBuildPreservesArgumentOrderAndLiteralCharacters(t *testing.T) {
	svc, dir := newAndroidBuildSvc(t)
	projectName := "Android ?@ 中文 $HOME \"quote\""
	if runtime.GOOS == "windows" {
		// Windows 文件名不允许问号和双引号，仍覆盖空格、非 ASCII 与合法元字符。
		projectName = "Android @ 中文 $HOME 'quote'"
	}
	projectDir := filepath.Join(dir, projectName)
	if err := os.Mkdir(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{
		"PROJECT_DIR": projectDir, "MODULE": ":feature:app", "VARIANT": "demoDebug",
		"BUILD_ARGS": `[{"flag":"-Pmessage","values":["中 文 \"quote\" 'single' $HOME $(printf hacked); ` + "`pwd`" + `\n下一行","","-Plooks-like-flag"]},{"flag":"--include-build","values":["other project"]},{"flag":"-Pmessage","values":["again"]}]`,
	}
	if err := svc.RunAction("android-build", params); err != nil {
		t.Fatal(err)
	}
	got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
	calls := readAndroidBuildCalls(t, dir)
	want := []string{"build", "gradle://?:feature:app@demoDebug", "--", "-Pmessage", "中 文 \"quote\" 'single' $HOME $(printf hacked); `pwd`\n下一行", "", "-Plooks-like-flag", "--include-build", "other project", "-Pmessage", "again"}
	if got.Status != "succeeded" || len(calls) != 2 || calls[1].Cwd != projectDir || !slices.Equal(calls[1].Args, want) {
		t.Fatalf("参数必须按顺序原样进入 argv：run=%+v calls=%+v want=%q", got, calls, want)
	}
}

func TestAndroidBuildPreservesNativeCLIArguments(t *testing.T) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	svc, dir := newAndroidBuildSvc(t)
	// 原生替身在 Windows 上是 exe，不经过 shell 替身掩盖 MSYS 参数转换。
	nativeName := "android-native"
	if runtime.GOOS == "windows" {
		nativeName += ".exe"
	}
	cmd := exec.Command(goPath, "build", "-o", filepath.Join(dir, "bin", nativeName), "./testdata/androidstub")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建原生 CLI 替身：%v\n%s", err, output)
	}
	nativePath := filepath.Join(dir, "bin", "android")
	if err := os.Remove(nativePath); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		nativePath += ".exe"
	}
	if err := os.Rename(filepath.Join(dir, "bin", nativeName), nativePath); err != nil {
		t.Fatal(err)
	}
	args := `[{"flag":"-Pprefix=/opt/demo","values":["/tmp/other project","/foo:/bar"]}]`
	if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir, "BUILD_ARGS": args}); err != nil {
		t.Fatal(err)
	}
	got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
	calls := readAndroidBuildCalls(t, dir)
	want := []string{"build", "gradle://?:app@debug", "--", "-Pprefix=/opt/demo", "/tmp/other project", "/foo:/bar"}
	if got.Status != "succeeded" || len(calls) != 2 || calls[1].ArgConv != "*" || !slices.Equal(calls[1].Args, want) {
		t.Fatalf("原生 CLI 参数转换必须关闭且 argv 原样保留：run=%+v calls=%+v", got, calls)
	}
}

func TestAndroidBuildFixturePreservesHostToolPath(t *testing.T) {
	originalPath := os.Getenv("PATH")
	newAndroidBuildSvc(t)
	if os.Getenv("PATH") != originalPath {
		t.Fatal("夹具只应隔离构建子进程 PATH，不能让宿主丢失 taskkill 等系统工具")
	}
}

func TestAndroidBuildKeepsExistingTemplateAndLiteralInputSemantics(t *testing.T) {
	args := `[{"flag":"-Pmessage","values":["${BUILD_MESSAGE}"]}]`
	cases := []struct {
		name string
		args any
		want string
	}{
		{"普通输入沿用变量展开", args, "configured"},
		{"字面值包装保留模板原文", map[string]any{"$literal": args}, "${BUILD_MESSAGE}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			if err := svc.SetGlobalConfig(map[string]string{"BUILD_MESSAGE": "configured"}); err != nil {
				t.Fatal(err)
			}
			if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir, "BUILD_ARGS": tc.args}); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			calls := readAndroidBuildCalls(t, dir)
			want := []string{"build", "gradle://?:app@debug", "--", "-Pmessage", tc.want}
			if got.Status != "succeeded" || len(calls) != 2 || !slices.Equal(calls[1].Args, want) {
				t.Fatalf("既有变量规则与 shell 字面值处理应保持一致：run=%+v calls=%+v", got, calls)
			}
		})
	}
}

func TestAndroidBuildRejectsInvalidArgumentsBeforeInvokingCLI(t *testing.T) {
	cases := []string{
		`[`, `null`, `"text"`, `[null]`, `[{"flag":1,"values":[]}]`,
		`[{"flag":"-Pfoo","values":null}]`, `[{"flag":"-Pfoo","values":[1]}]`,
		`[{"flag":"--offline","values":[],"unknown":true}]`, `[] []`,
		`[{"flag":"-Pfoo","values":["before\u0000after"]}]`,
		`[{"flag":"--offline\u0000","values":[]}]`,
	}
	for _, args := range cases {
		t.Run(args, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir, "BUILD_ARGS": args}); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			assertAndroidBuildError(t, svc, got, "BUILD_ARGS")
			if calls := readAndroidBuildCalls(t, dir); len(calls) != 0 {
				t.Fatalf("非法参数不得调用 CLI：%+v", calls)
			}
		})
	}
}

func TestAndroidBuildRejectsInvalidTargetBeforeInvokingCLI(t *testing.T) {
	cases := []struct{ key, value string }{
		{"PROJECT_DIR", ""}, {"PROJECT_DIR", "/nonexistent/android-project"},
		{"MODULE", ""}, {"MODULE", "app"}, {"MODULE", ":"}, {"MODULE", ":app@release"},
		{"MODULE", ":app?:other"}, {"MODULE", ":app:*"}, {"MODULE", ":app,other"},
		{"VARIANT", ""}, {"VARIANT", "debug@release"}, {"VARIANT", "debug,release"},
		{"VARIANT", "debug?other"}, {"VARIANT", "debug release"}, {"VARIANT", "*"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			params := map[string]any{"PROJECT_DIR": dir, tc.key: tc.value}
			if err := svc.RunAction("android-build", params); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			assertAndroidBuildError(t, svc, got, tc.key)
			if calls := readAndroidBuildCalls(t, dir); len(calls) != 0 {
				t.Fatalf("无效构建目标不得调用 CLI：%+v", calls)
			}
		})
	}
}

func TestAndroidBuildReportsMissingToolsAndUnsupportedCLI(t *testing.T) {
	cases := []struct{ name, tool, helpExit, message string }{
		{"缺少 CLI", "android", "0", "Android CLI"},
		{"缺少 jq", "jq", "0", "缺少 jq"},
		{"CLI 不支持 build", "", "2", "Android CLI"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, dir := newAndroidBuildSvc(t)
			if tc.tool != "" {
				if err := os.Remove(filepath.Join(dir, "bin", tc.tool)); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FAKE_ANDROID_HELP_EXIT", tc.helpExit)
			if err := svc.RunAction("android-build", map[string]any{"PROJECT_DIR": dir}); err != nil {
				t.Fatal(err)
			}
			got := waitAndroidBuildFinished(t, svc, dir, 1)[0]
			assertAndroidBuildError(t, svc, got, tc.message)
			calls := readAndroidBuildCalls(t, dir)
			if tc.tool != "" && len(calls) != 0 || tc.tool == "" && (len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"build", "--help"})) {
				t.Fatalf("前置条件不满足时不得构建或回退：%+v", calls)
			}
		})
	}
}

func assertAndroidBuildError(t *testing.T, svc *Service, got RunItem, message string) {
	t.Helper()
	if got.Status != "failed" || got.ExitCode == 0 {
		t.Fatalf("应明确失败：%+v", got)
	}
	events, err := svc.GetRunEvents(got.ID)
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	for _, event := range events {
		if event.Stream == "stderr" {
			stderr.WriteString(event.Line)
		}
	}
	if !strings.Contains(stderr.String(), message) {
		t.Fatalf("错误应包含 %q，实际 stderr=%q", message, stderr.String())
	}
}

func readAndroidBuildCalls(t *testing.T, dir string) []androidBuildCall {
	t.Helper()
	file, err := os.Open(filepath.Join(dir, "android-calls.ndjson"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var calls []androidBuildCall
	for {
		var call androidBuildCall
		if err := decoder.Decode(&call); errors.Is(err, io.EOF) {
			return calls
		} else if err != nil {
			t.Fatalf("读取假 CLI 的调用记录：%v", err)
		}
		calls = append(calls, androidBuildCall{Cwd: filepath.Clean(call.Cwd), Args: call.Args, ArgConv: call.ArgConv})
	}
}

func newAndroidBuildSvc(t *testing.T) (*Service, string) {
	t.Helper()
	source, err := filepath.Abs(filepath.Join("..", "..", "actions", "android-build.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read delivered android-build action %q: %v", source, err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	actionsDir := filepath.Join(dir, "actions")
	if err := os.Mkdir(actionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 仅隔离构建子进程，Go 测试进程仍可访问 taskkill 等宿主工具。
	body = append(body, []byte("  env:\n    PATH: "+strconv.Quote(filepath.Join(dir, "bin"))+"\n")...)
	if err := os.WriteFile(filepath.Join(actionsDir, "android-build.yaml"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	installFakeAndroid(t, dir)
	svc := New(registry.Load(actionsDir, dir), nil, dir,
		filepath.Join(dir, "config.yaml"), filepath.Join(dir, "fragments.yaml"))
	loaded := svc.ListActions()
	if len(loaded.Errors) != 0 || len(loaded.Actions) != 1 || loaded.Actions[0].ID != "android-build" {
		t.Fatalf("delivered android-build action did not load: %+v", loaded)
	}
	t.Cleanup(func() {
		svc.CancelWorkflow("build-check")
		svc.CancelAction("android-build")
		waitAndroidBuildFinished(t, svc, dir, 0)
	})
	return svc, dir
}

func assertAndroidBuildTimeout(t *testing.T, svc *Service) {
	t.Helper()
	body, err := svc.GetActionYaml("android-build")
	if err != nil {
		t.Fatal(err)
	}
	def, err := registry.ParseAction([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	got, err := time.ParseDuration(def.Command.Timeout)
	if err != nil || got != 10*time.Minute {
		t.Fatalf("default build timeout = %q (%v), want 10m", def.Command.Timeout, err)
	}
}

const fakeAndroidBuildScript = `#!/bin/sh
set -eu
cwd=$PWD
if [ "${OS-}" = Windows_NT ]; then
    cwd=$(pwd -W)
fi
MSYS2_ARG_CONV_EXCL='*' jq -cn --arg cwd "$cwd" --args '{cwd: $cwd, args: $ARGS.positional}' -- "$@" >> "$FAKE_ANDROID_LOG"
if [ "$#" -eq 2 ] && [ "$1" = build ] && [ "$2" = --help ]; then
    printf '%s\n' 'Usage: android build [<reference>] [-- <build_args>]'
    exit "$FAKE_ANDROID_HELP_EXIT"
fi
printf '%s\n' "$FAKE_ANDROID_STDOUT"
if [ -n "$FAKE_ANDROID_STDERR" ]; then
    printf '%s\n' "$FAKE_ANDROID_STDERR" >&2
fi
if [ "$FAKE_ANDROID_BLOCK" = 1 ]; then
    sleep 30
fi
exit "$FAKE_ANDROID_EXIT"
`

func installFakeAndroid(t *testing.T, dir string) {
	t.Helper()
	binDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 仅开放夹具所需工具，禁止误用宿主 Android CLI、Gradle、SDK 或网络工具。
	for _, tool := range []string{"bash", "jq", "sleep"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("fake android fixture requires %s on PATH: %v", tool, err)
		}
		if tool == "bash" {
			t.Setenv("BASH_PATH", path)
		}
		// 用转发脚本代替 symlink，避免 Windows 额外权限和二进制动态依赖问题。
		quotedPath := "'" + strings.ReplaceAll(filepath.ToSlash(path), "'", "'\\''") + "'"
		wrapper := "#!/bin/sh\nexec " + quotedPath + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(binDir, tool), []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(binDir, "android"), []byte(fakeAndroidBuildScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ANDROID_LOG", filepath.Join(dir, "android-calls.ndjson"))
	t.Setenv("FAKE_ANDROID_HELP_EXIT", "0")
	t.Setenv("FAKE_ANDROID_STDOUT", "build-ok")
	t.Setenv("FAKE_ANDROID_STDERR", "")
	t.Setenv("FAKE_ANDROID_EXIT", "0")
	t.Setenv("FAKE_ANDROID_BLOCK", "0")
}

type androidBuildCall struct {
	Cwd     string   `json:"cwd"`
	Args    []string `json:"args"`
	ArgConv string   `json:"argConv"`
}

func assertAndroidBuildDefaultCalls(t *testing.T, dir, projectDir string) {
	t.Helper()
	calls := readAndroidBuildCalls(t, dir)
	if len(calls) != 2 || !slices.Equal(calls[0].Args, []string{"build", "--help"}) {
		t.Fatalf("want build capability check followed by one build, got %+v", calls)
	}
	build := calls[1]
	wantArgs := []string{"build", "gradle://?:app@debug", "--"}
	if build.Cwd != projectDir || !slices.Equal(build.Args, wantArgs) {
		t.Fatalf("build invocation = %+v, want cwd %q and argv %q", build, projectDir, wantArgs)
	}
}

func waitAndroidBuildFinished(t *testing.T, svc *Service, dir string, want int) []RunItem {
	t.Helper()
	return waitRuns(t, svc, want, func(runs []RunItem) bool {
		if !allSettled(runs) {
			return false
		}
		// 记录先落终态，执行 goroutine 随后才释放目标锁。
		for _, name := range []string{"action-android-build.lock", "workflow-build-check.lock"} {
			_, err := os.Stat(filepath.Join(dir, "runs", "locks", name))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("等待构建收尾：%v", err)
			}
			if err == nil {
				return false
			}
		}
		return true
	})
}
