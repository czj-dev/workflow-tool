package adb

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"workflow-tool/internal/adbcore"
)

// 结果码是读屏/触手类 operation 写进 step outputs（code 键）的统一失败原因词汇表，
// 工作流据此分支：if: steps.<id>.outputs.code == 'TARGET_NOT_FOUND'。
// 退出码只有「参数错误 2 / 其余失败 1」两档，细分原因看 code。
const (
	CodeOK               = "OK"
	CodeDeviceOffline    = "DEVICE_OFFLINE"    // 设备不在线、未授权、未连接
	CodeADBError         = "ADB_ERROR"         // adb 命令失败（非超时、非设备离线）
	CodeTargetNotFound   = "TARGET_NOT_FOUND"  // 目标文本/元素/应用不存在
	CodeAmbiguousTarget  = "AMBIGUOUS_TARGET"  // 多个命中且未用 INDEX 消歧
	CodeTimeout          = "TIMEOUT"           // 时限内未达成
	CodeScreenshotFailed = "SCREENSHOT_FAILED" // 截图未能产出有效文件
	CodeInvalidParam     = "INVALID_PARAM"     // 参数缺失或非法
)

// reservedOutputs 是每个 operation 都有的保留键，由 runner 定（handler 写了也不算）。
func reservedOutputs(exitCode int, success bool) map[string]string {
	return map[string]string{
		"exit_code": fmt.Sprint(exitCode),
		"success":   fmt.Sprint(success),
	}
}

// ExitCodeFor 把结果码映射为退出码：OK 为 0，INVALID_PARAM 为 2，其余失败为 1。
func ExitCodeFor(code string) int {
	switch code {
	case CodeOK:
		return 0
	case CodeInvalidParam:
		return 2
	}
	return 1
}

// deviceNotFoundRe 兼容 adb 的两种措辞：`device not found` 与带 serial 的
// `device 'ABC123' not found`（指定了不存在的 serial 时的实际报错）。
var deviceNotFoundRe = regexp.MustCompile(`device\s+(?:'[^']*'\s+)?not found`)

// ClassifyADBError 按 adb 的报错文本归类：设备不在线 / 未找到 / 未授权 / 未连接归
// DEVICE_OFFLINE，其余归 ADB_ERROR。
func ClassifyADBError(detail string) string {
	lower := strings.ToLower(detail)
	for _, fragment := range []string{"offline", "unauthorized", "no devices"} {
		if strings.Contains(lower, fragment) {
			return CodeDeviceOffline
		}
	}
	if deviceNotFoundRe.MatchString(lower) {
		return CodeDeviceOffline
	}
	return CodeADBError
}

// codeRetryable 报告某结果码的失败是否值得原样重试：参数错误重试必然再失败，
// 其余（目标暂未出现、超时、设备离线）换个时间点可能成功。
func codeRetryable(code string) bool {
	return code != CodeInvalidParam
}

// oneLine 把多行文本压成一行（adb 的 stderr 常带换行，而失败时 stderr 只发一行）。
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// clip 把文本截到最多 n 个 rune（超出以 … 结尾），避免 adb 的长输出撑爆一行原因。
func clip(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// Failure 是归类后的 adb 命令失败：Code 是结果码（DEVICE_OFFLINE / ADB_ERROR），
// Message 是一行可读原因。采集函数与 Run 都以 error 形式返回它，交给 OpContext.Result
// 或读屏/触手 handler 收口。ctx 结束（用户取消 / 超时）不包成 Failure，原样返回 ctx 错误。
type Failure struct {
	Code    string
	Message string
}

func (f *Failure) Error() string { return f.Message }

// NewFailure 构造带一行可读原因的 Failure（压成一行并截断，避免 adb 长输出撑爆原因）。
func NewFailure(code, format string, args ...any) *Failure {
	return &Failure{Code: code, Message: clip(oneLine(fmt.Sprintf(format, args...)), 300)}
}

// FailResult 构造带结果码的失败产物：只向 stderr 发一行可读原因（同一行也是
// outputs.message），退出码按 ExitCodeFor，Outputs 带 code / message。
func FailResult(op *OpContext, code, message string) OpResult {
	message = oneLine(message)
	if message == "" {
		message = code
	}
	op.EmitStderr(message)
	return OpResult{
		ExitCode: ExitCodeFor(code),
		Err:      adbcore.NewOperationError(op.Operation, message, "", codeRetryable(code)),
		Stderr:   message,
		Outputs:  map[string]string{"code": code, "message": message},
	}
}

// Result 把采集函数 / Run 返回的错误收口成可交回的产物：
//   - *Failure → FailResult（code 决定退出码）；
//   - 动作超时封顶先到期（见 WithCap）→ code 为 TIMEOUT，原因注明 command.timeout 先到；
//   - 其余 ctx 错误（用户取消、外部超时）→ 沿用既有语义：退出码 -1 + ctx 错误，不产生 code。
func (op *OpContext) Result(err error) OpResult {
	var f *Failure
	if errors.As(err, &f) {
		return FailResult(op, f.Code, f.Message)
	}
	message, outputs := err.Error(), map[string]string(nil)
	if errors.Is(err, context.DeadlineExceeded) && op.CapFired() {
		message = fmt.Sprintf("动作超时先到期（command.timeout %s），操作被整体终止: %v", op.Timeout, err)
		outputs = map[string]string{"code": CodeTimeout, "message": message}
		op.EmitStderr(message)
	}
	return OpResult{ExitCode: -1, Err: err, Stderr: message, Outputs: outputs}
}

// Run 执行一条针对当前设备的 adb 命令，供读屏/触手这类需要归类失败的 handler 使用。
// what 是这条命令的可读名（进失败原因）。成功返回 (res, nil)；非零退出返回 (res, *Failure)，
// res 留给要按输出再细分的调用方（如 pm path）；起不来返回 (nil, *Failure)；ctx 结束原样返回。
func Run(op *OpContext, what string, args ...string) (*adbcore.ExecResult, error) {
	res, err := adbcore.RunCommand(op.Ctx, op.Adb(args...))
	if res == nil {
		if op.Ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, &Failure{Code: CodeADBError, Message: what + " 失败: " + err.Error()}
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		return res, &Failure{
			Code:    ClassifyADBError(detail),
			Message: fmt.Sprintf("%s 失败（exit %d）: %s", what, res.ExitCode, clip(oneLine(detail), 200)),
		}
	}
	return res, nil
}

// WithCap 给 ctx 加「动作超时封顶」并返回带封顶 ctx 的 OpContext 副本：command.timeout
// 到点时整个 operation（含所有轮询循环与其中的每条 adb 命令）一并终止，调用方 defer
// 返回的 cancel。Timeout 非正时原样返回、不加封顶。
func (op *OpContext) WithCap() (*OpContext, context.CancelFunc) {
	if op.Timeout <= 0 || !op.capAt.IsZero() {
		return op, func() {}
	}
	ctx, cancel := context.WithTimeout(op.Ctx, op.Timeout)
	capped := *op
	capped.Ctx = ctx
	capped.capAt, _ = ctx.Deadline()
	return &capped, cancel
}

// CapFired 报告动作超时封顶是否已到点（用于把 DeadlineExceeded 与外部超时、用户取消
// 区分开：Result 据此归 TIMEOUT，触手 handler 据此决定失败后还留不留证）。
func (op *OpContext) CapFired() bool {
	return !op.capAt.IsZero() && !time.Now().Before(op.capAt)
}
