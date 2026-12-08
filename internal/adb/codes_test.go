package adb

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// handler 写进 OpResult.Outputs 的键由 ADBRunner 合并进 Result.Outputs；
// exit_code / success 是 runner 定的保留键，handler 写了也不算。
func TestRunMergesHandlerOutputs(t *testing.T) {
	RegisterOperation("test-outputs-merge", func(op *OpContext) OpResult {
		return OpResult{Outputs: map[string]string{
			"code": CodeTargetNotFound, "message": "未找到",
			"exit_code": "0", "success": "true",
		}, ExitCode: 1, Err: errors.New("x")}
	})
	r := &ADBRunner{Dev: &fakeDev{resolve: "DEV"}, Operation: "test-outputs-merge"}
	res := r.Run(context.Background(), map[string]any{}, nil)

	want := map[string]string{
		"exit_code": "1", "success": "false",
		"code": CodeTargetNotFound, "message": "未找到",
	}
	for k, v := range want {
		if res.Outputs[k] != v {
			t.Errorf("Outputs[%q] = %q, want %q (all: %v)", k, res.Outputs[k], v, res.Outputs)
		}
	}
	if len(res.Outputs) != len(want) {
		t.Fatalf("unexpected extra outputs: %v", res.Outputs)
	}
}

// 没写 Outputs 的 handler（既有域全部如此）仍然只有两个保留键。
func TestRunWithoutHandlerOutputsKeepsReservedKeys(t *testing.T) {
	RegisterOperation("test-outputs-empty", func(op *OpContext) OpResult { return OpResult{} })
	r := &ADBRunner{Dev: &fakeDev{resolve: "DEV"}, Operation: "test-outputs-empty"}
	res := r.Run(context.Background(), map[string]any{}, nil)
	if res.Outputs["exit_code"] != "0" || res.Outputs["success"] != "true" || len(res.Outputs) != 2 {
		t.Fatalf("Outputs = %v", res.Outputs)
	}
}

// handler 经 OpContext.Builtin 读 CURRENT_TIME 等内置变量。
type mapBuiltins map[string]string

func (m mapBuiltins) Resolve(ctx context.Context, name string) (string, bool) {
	v, ok := m[name]
	return v, ok
}

func TestRunPassesBuiltinsToHandler(t *testing.T) {
	var got BuiltinResolver
	RegisterOperation("test-builtins", func(op *OpContext) OpResult {
		got = op.Builtin
		return OpResult{}
	})
	r := &ADBRunner{
		Dev: &fakeDev{resolve: "DEV"}, Operation: "test-builtins",
		Builtins: mapBuiltins{"CURRENT_TIME": "1755590400000", "ADB_SERIAL": "DEV"},
	}
	r.Run(context.Background(), map[string]any{}, nil)

	if got == nil {
		t.Fatal("handler 未拿到 Builtins")
	}
	if v, ok := got.Resolve(context.Background(), "CURRENT_TIME"); !ok || v != "1755590400000" {
		t.Fatalf("CURRENT_TIME = %q, %v", v, ok)
	}
}

// runner 级早失败（没进 handler）同样产出 code：无设备 → DEVICE_OFFLINE，
// 未知 operation → INVALID_PARAM；退出码沿用既有的 -1。
func TestRunEarlyFailuresCarryCode(t *testing.T) {
	// 无设备一例要先有合法 operation，否则先撞上「未知 operation」分支。
	RegisterOperation("test-early-no-device", func(op *OpContext) OpResult {
		t.Error("无设备时不应调用 handler")
		return OpResult{}
	})
	cases := []struct {
		name, operation, code string
		dev                   *fakeDev
	}{
		{"no device", "test-early-no-device", CodeDeviceOffline, &fakeDev{resolve: ""}},
		{"unknown operation", "no-such-operation", CodeInvalidParam, &fakeDev{resolve: "DEV"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &ADBRunner{Dev: c.dev, Operation: c.operation}
			res := r.Run(context.Background(), map[string]any{}, nil)
			if res.ExitCode != -1 {
				t.Errorf("ExitCode = %d, want -1", res.ExitCode)
			}
			if res.Outputs["code"] != c.code {
				t.Errorf("code = %q, want %q (all: %v)", res.Outputs["code"], c.code, res.Outputs)
			}
			if res.Outputs["success"] != "false" || res.Outputs["message"] == "" {
				t.Errorf("Outputs = %v", res.Outputs)
			}
		})
	}
}

// 退出码只有两档：参数错误 2，其余失败 1；OK 为 0。
func TestExitCodeFor(t *testing.T) {
	for code, want := range map[string]int{
		CodeOK: 0, CodeInvalidParam: 2,
		CodeDeviceOffline: 1, CodeADBError: 1, CodeTargetNotFound: 1,
		CodeAmbiguousTarget: 1, CodeTimeout: 1, CodeScreenshotFailed: 1,
	} {
		if got := ExitCodeFor(code); got != want {
			t.Errorf("ExitCodeFor(%s) = %d, want %d", code, got, want)
		}
	}
}

// adb 报错文本含 offline / device not found / unauthorized / no devices 归
// DEVICE_OFFLINE，其余归 ADB_ERROR；匹配不区分大小写。
func TestClassifyADBError(t *testing.T) {
	cases := map[string]string{
		"error: device offline":                           CodeDeviceOffline,
		"adb: device 'ABC123' not found":                  CodeDeviceOffline,
		"adb.exe: device unauthorized.\nThis adb server":  CodeDeviceOffline,
		"adb: no devices/emulators found":                 CodeDeviceOffline,
		"adb: failed to install":                          CodeADBError,
		"cat: /sdcard/window_dump.xml: Permission denied": CodeADBError,
		"": CodeADBError,
	}
	for detail, want := range cases {
		if got := ClassifyADBError(detail); got != want {
			t.Errorf("ClassifyADBError(%q) = %s, want %s", detail, got, want)
		}
	}
}

func newTestOp(ctx context.Context, timeout time.Duration) *OpContext {
	return &OpContext{Ctx: ctx, Operation: "test", Timeout: timeout}
}

// adb 起不来（可执行文件不存在）→ ADB_ERROR，不是 ctx 错误。
func TestRunSpawnFailureIsADBError(t *testing.T) {
	op := newTestOp(context.Background(), 5*time.Second)
	op.adbPath = filepath.Join(t.TempDir(), "no-such-adb")

	_, err := Run(op, "测试命令", "shell", "true")
	var f *Failure
	if !errors.As(err, &f) || f.Code != CodeADBError {
		t.Fatalf("err = %v, want *Failure{ADB_ERROR}", err)
	}
	res := op.Result(err)
	if res.ExitCode != 1 || res.Outputs["code"] != CodeADBError {
		t.Fatalf("res = %+v, outputs %v", res, res.Outputs)
	}
}

// 动作超时封顶先到期（command.timeout 早于 TIMEOUT_S）：code 仍是 TIMEOUT，
// 退出码与 err 沿用既有超时语义（-1 + ctx 错误）。
func TestCapTimeoutResultIsTimeoutCode(t *testing.T) {
	op, done := newTestOp(context.Background(), 10*time.Millisecond).WithCap()
	defer done()
	<-op.Ctx.Done()

	res := op.Result(context.DeadlineExceeded)
	if res.ExitCode != -1 {
		t.Errorf("ExitCode = %d, want -1", res.ExitCode)
	}
	if !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Errorf("Err = %v, want DeadlineExceeded", res.Err)
	}
	if res.Outputs["code"] != CodeTimeout {
		t.Errorf("code = %q, want TIMEOUT", res.Outputs["code"])
	}
	if res.Stderr == "" || res.Outputs["message"] != res.Stderr {
		t.Errorf("stderr 与 message 应是同一行可读原因，got %q / %q", res.Stderr, res.Outputs["message"])
	}
}

// 用户取消沿用既有语义：-1 + ctx 错误，不产生 code。
func TestCancelResultKeepsExistingSemantics(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	op, done := newTestOp(ctx, time.Minute).WithCap()
	defer done()
	cancel()

	res := op.Result(context.Canceled)
	if res.ExitCode != -1 || !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("res = exit %d err %v", res.ExitCode, res.Err)
	}
	if _, ok := res.Outputs["code"]; ok {
		t.Fatalf("取消不应带 code: %v", res.Outputs)
	}
}

// 没加封顶的 op 遇到超时错误按既有 -1 语义处理（外部超时）。
func TestDeadlineWithoutCapStaysMinusOne(t *testing.T) {
	op := newTestOp(context.Background(), time.Minute)
	res := op.Result(context.DeadlineExceeded)
	if res.ExitCode != -1 || res.Err != context.DeadlineExceeded {
		t.Fatalf("res = exit %d err %v", res.ExitCode, res.Err)
	}
	if _, ok := res.Outputs["code"]; ok {
		t.Fatalf("外部超时不产生 code: %v", res.Outputs)
	}
}

// WithCap 返回副本，不改调用方持有的 op；Timeout 非正时不封顶。
func TestWithCapCopiesOpContext(t *testing.T) {
	orig := newTestOp(context.Background(), time.Minute)
	capped, done := orig.WithCap()
	defer done()
	if capped == orig {
		t.Fatal("WithCap 应返回副本")
	}
	if _, ok := orig.Ctx.Deadline(); ok {
		t.Fatal("原 op 的 ctx 不应带 deadline")
	}
	if _, ok := capped.Ctx.Deadline(); !ok {
		t.Fatal("封顶后的 ctx 应带 deadline")
	}

	zero := newTestOp(context.Background(), 0)
	if c, done := zero.WithCap(); c != zero {
		done()
		t.Fatal("Timeout 非正时原样返回")
	}
}
