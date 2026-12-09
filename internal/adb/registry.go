// Package adb 提供 command.adb 形态的执行框架：ADBRunner 按 operation 分发到
// 各域 handler。各域子包（package/logcat/file/scrcpy）在自己的 init() 中调用
// RegisterOperation 自登记，避免多 agent 并行写共享文件。
package adb

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"workflow-tool/internal/adbcore"
	"workflow-tool/internal/runner"
)

// EmitFunc 与 runner.EmitFunc 同签名（stream 为 stdout/stderr/progress）。
// 用类型别名，使域子包只依赖 adb 包而不直接依赖 runner。
type EmitFunc = runner.EmitFunc

// OpContext 是单次 operation 调用的运行时上下文，由 ADBRunner 构造并传给 handler。
type OpContext struct {
	Ctx       context.Context
	Operation string
	Serial    string // 解析到的激活设备 serial（可能为 ""）
	Params    map[string]any
	Emit      EmitFunc
	Timeout   time.Duration
	// Builtin 是内置变量解析（CURRENT_DATE / CURRENT_TIME / ADB_SERIAL），可空。
	// 读屏/触手 handler 经它取 CURRENT_TIME 拼接默认文件名。
	Builtin BuiltinResolver

	// Control 是可选的运行期控制通道（api 层创建、经 ADBRunner 注入；当前仅
	// logcat-stream 使用，消息类型 logcat.FilterUpdate）。通道从不关闭：运行结束后
	// 簿记清除引用、GC 回收，因此发送侧必须非阻塞投递（缓冲见 api.controlChanCap）。
	Control chan any

	// capAt 是 WithCap 给 ctx 加的动作超时 deadline（零值 = 未封顶）。
	capAt time.Time

	adbPath      string
	fastbootPath string
	scrcpyPath   string
}

// Adb 构造针对当前设备的 adb ExecRequest（serial 非空时前置 -s serial）。
func (op *OpContext) Adb(args ...string) adbcore.ExecRequest {
	full := make([]string, 0, len(args)+2)
	if op.Serial != "" {
		full = append(full, "-s", op.Serial)
	}
	full = append(full, args...)
	return adbcore.ExecRequest{Command: op.adbPath, Args: full, Timeout: op.Timeout}
}

// AdbGlobal 构造不带 -s serial 的 adb ExecRequest（如 devices）。
func (op *OpContext) AdbGlobal(args ...string) adbcore.ExecRequest {
	return adbcore.ExecRequest{Command: op.adbPath, Args: args, Timeout: op.Timeout}
}

// AdbStream 构造流式 adb 请求（\n+\r 切行）。capture=true 同时缓存全量输出。
func (op *OpContext) AdbStream(capture bool, onLine func(stream, line string), args ...string) adbcore.StreamingRequest {
	req := op.Adb(args...)
	return adbcore.StreamingRequest{
		Command: req.Command, Args: req.Args, Timeout: req.Timeout,
		Capture: capture, OnLine: onLine,
	}
}

// AdbStreamPTY 与 AdbStream 类似，但启用 PTY（让 adb 认为连着终端）——
// push/pull/install 等操作的进度只有在 stdout 是 TTY 时才会输出。
func (op *OpContext) AdbStreamPTY(capture bool, onLine func(stream, line string), args ...string) adbcore.StreamingRequest {
	req := op.Adb(args...)
	return adbcore.StreamingRequest{
		Command: req.Command, Args: req.Args, Timeout: req.Timeout,
		Capture: capture, UsePTY: true, OnLine: onLine,
	}
}

// Fastboot 构造 fastboot ExecRequest（serial 非空时前置 -s serial）。
func (op *OpContext) Fastboot(args ...string) adbcore.ExecRequest {
	full := make([]string, 0, len(args)+2)
	if op.Serial != "" {
		full = append(full, "-s", op.Serial)
	}
	full = append(full, args...)
	return adbcore.ExecRequest{Command: op.fastbootPath, Args: full, Timeout: op.Timeout}
}

// AdbPath / ScrcpyPath 返回解析到的二进制路径。
func (op *OpContext) AdbPath() string    { return op.adbPath }
func (op *OpContext) ScrcpyPath() string { return op.scrcpyPath }

// ParamStr 取 params[key] 的字符串值（fmt.Sprint + trim）。缺失返回 ""。
func (op *OpContext) ParamStr(key string) string {
	v, ok := op.Params[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// ParamBool 取 params[key] 的布尔值。
func (op *OpContext) ParamBool(key string) bool {
	v, ok := op.Params[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(t))
		return b
	default:
		return false
	}
}

// EmitStdout / EmitStderr / EmitProgress 是 emit 的便捷封装。
func (op *OpContext) EmitStdout(line string) {
	if op.Emit != nil {
		op.Emit("stdout", line)
	}
}
func (op *OpContext) EmitStderr(line string) {
	if op.Emit != nil {
		op.Emit("stderr", line)
	}
}
func (op *OpContext) EmitProgress(line string) {
	if op.Emit != nil {
		op.Emit("progress", line)
	}
}

// OpResult 是 handler 的产物。
type OpResult struct {
	ExitCode int
	Err      error
	Stdout   string // 可选：供 output 协议/捕获使用
	Stderr   string
	// Outputs 可选：handler 产出的结构化结果（如 code / message / elements），由
	// ADBRunner 合并进 runner.Result.Outputs，进而成为工作流的 step outputs。
	// exit_code / success 是 runner 定的保留键，写了也会被忽略。
	Outputs map[string]string
}

// Handler 处理单个 operation。
type Handler func(op *OpContext) OpResult

var (
	routeMu sync.RWMutex
	routes  = map[string]Handler{}
)

// RegisterOperation 注册一个 operation handler。各域包在 init() 中调用。
// 重复注册 panic（编程错误，尽早暴露）。
func RegisterOperation(name string, h Handler) {
	routeMu.Lock()
	defer routeMu.Unlock()
	if _, exists := routes[name]; exists {
		panic("adb: duplicate operation registration: " + name)
	}
	if h == nil {
		panic("adb: nil handler for operation: " + name)
	}
	routes[name] = h
}

// LookupOperation 按名取已注册的 handler（未注册时 ok=false）。各域的测试经它走真实
// 登记表调用 handler，不绕开 init() 自登记这一层。
func LookupOperation(name string) (Handler, bool) {
	routeMu.RLock()
	defer routeMu.RUnlock()
	h, ok := routes[name]
	return h, ok
}

// RegisteredOperations 返回已注册 operation 名（字母序），供调试/文档。
func RegisteredOperations() []string {
	routeMu.RLock()
	defer routeMu.RUnlock()
	out := make([]string, 0, len(routes))
	for k := range routes {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
