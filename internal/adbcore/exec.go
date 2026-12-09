package adbcore

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os/exec"
	"sync"
	"time"
)

// ExecRequest 是一次进程执行的入参。
type ExecRequest struct {
	Command string
	Args    []string
	Timeout time.Duration
}

// ExecResult 是进程执行的产物。
type ExecResult struct {
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exitCode"`
	Duration time.Duration `json:"duration"`
}

// newCommand 构造受 ctx 控制的子进程：取消/超时时杀掉整个进程组。
// 必须用 CommandContext 而非 Command——后者完全无视 ctx，无设备时 adb 会挂在
// "- waiting for device -" 上永不退出，动作便永远停在「运行中」且停止按钮无效。
func newCommand(ctx context.Context, req ExecRequest) *exec.Cmd {
	cmd := exec.CommandContext(ctx, req.Command, req.Args...)
	configureChild(cmd)
	// 与 RunStreaming 的取消路径一致：杀整组而非只杀直接子进程
	// （adb 客户端可能已 fork 出子进程，只杀父进程会留下孤儿并卡住管道）。
	cmd.Cancel = func() error {
		// 组杀会漏掉取消那一刻正在出世的子进程，它握着管道时 Wait 会一直等到管道关闭。
		// 只在取消路径上限定这段等待（正常退出仍是读到 EOF 为止），到点由 os/exec 关掉
		// 管道放行；漏网的孤儿由调用方在命令返回后补杀。os/exec 先调 Cancel 再读 WaitDelay。
		cmd.WaitDelay = killSettleDelay
		killGroup(cmd)
		return nil
	}
	return cmd
}

// killSettleDelay 是组杀之后等命令收尾的时长：正常情况下进程一死命令立刻返回，只有躲过
// 组杀的孤儿子进程才会让这里等到头，触发补杀（取值与 runner 一致）。
const killSettleDelay = 500 * time.Millisecond

// cancelKill 是 ctx 取消后的收尾：杀掉整个进程组，再等命令收尾（waitCh）。组杀会漏掉取消
// 那一刻正在出世的子进程——它留在原来的进程组里，握着管道不松手，waitCh 就一直不来。
// 没在 killSettleDelay 内收尾就按进程组补杀一次（同 runner.Run）。
func cancelKill(cmd *exec.Cmd, waitCh <-chan error) {
	killGroup(cmd)
	timer := time.NewTimer(killSettleDelay)
	select {
	case <-waitCh:
		timer.Stop()
	case <-timer.C:
		killSurvivors(cmd)
		<-waitCh
	}
}

// RunCommand 执行进程并捕获全部 stdout/stderr（超时由 req.Timeout 控制）。
// ctx 取消或超时时返回 (nil, ctx.Err())，与 RunStreaming 语义一致。
func RunCommand(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	cmd := newCommand(ctx, req)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)
	if ctxErr := ctx.Err(); ctxErr != nil {
		// 组杀漏掉的孤儿子进程还在原来的进程组里，按组补杀，不让它留在后台
		killSurvivors(cmd)
		return nil, ctxErr
	}

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, NewOperationError("exec", "failed to run process", err.Error(), true)
		}
	}
	return &ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Duration: duration,
	}, err
}

// RunCommandWithStdin 执行一个需要 stdin 输入的进程（取消语义同 RunCommand）。
func RunCommandWithStdin(ctx context.Context, req ExecRequest, stdin string) (*ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	cmd := newCommand(ctx, req)
	cmd.Stdin = bytes.NewBufferString(stdin)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	duration := time.Since(start)
	if ctxErr := ctx.Err(); ctxErr != nil {
		// 同 RunCommand：补杀躲过组杀的孤儿子进程
		killSurvivors(cmd)
		return nil, ctxErr
	}

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, NewOperationError("exec", "failed to run process", err.Error(), true)
		}
	}
	return &ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Duration: duration,
	}, err
}

// StreamingRequest 扩展 ExecRequest，提供逐行回调。
// Capture=false 时不缓存（适合 logcat/进度这类长流，避免内存膨胀）。
type StreamingRequest struct {
	Command string
	Args    []string
	Timeout time.Duration
	Capture bool // true=把 stdout/stderr 全量缓存进 ExecResult
	// UsePTY=true 时用伪终端启动子进程（非 Windows 生效）——adb push/install 只有在
	// stdout 是 TTY 时才打印 [NN%] 进度，走 pipe 直接静默；这里让 adb 认为连着终端，
	// 进度就正常输出到 stdout。Windows adb 不检查 isatty，此字段无效果。
	UsePTY bool
	OnLine func(stream, line string)
}

// RunStreaming 启动进程并逐行流式回调（\n 与 \r 都切行，适配 adb 进度刷新）。
// 超时/取消时杀整个进程组。Capture 控制是否同时缓存全量输出。
// req.UsePTY=true 时优先用伪终端启动（非 Windows），失败或不支持则回退 pipe。
func RunStreaming(ctx context.Context, req StreamingRequest) (*ExecResult, error) {
	if req.UsePTY {
		if res, err, ok := runStreamingPTY(ctx, req); ok {
			return res, err
		}
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	cmd := exec.Command(req.Command, req.Args...)
	configureChild(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, NewOperationError("exec", "failed to create stdout pipe", err.Error(), true)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, NewOperationError("exec", "failed to create stderr pipe", err.Error(), true)
	}
	if err := cmd.Start(); err != nil {
		return nil, NewOperationError("exec", "failed to start process", err.Error(), true)
	}

	start := time.Now()
	var stdoutBuf, stderrBuf bytes.Buffer
	var bufMu sync.Mutex
	var wg sync.WaitGroup

	scan := func(r io.Reader, stream string, buf *bytes.Buffer) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		sc.Split(scanProgressLines)
		for sc.Scan() {
			line := sc.Text()
			if req.Capture {
				bufMu.Lock()
				buf.WriteString(line)
				buf.WriteByte('\n')
				bufMu.Unlock()
			}
			if req.OnLine != nil {
				req.OnLine(stream, line)
			}
		}
	}
	wg.Add(2)
	go scan(stdoutPipe, "stdout", &stdoutBuf)
	go scan(stderrPipe, "stderr", &stderrBuf)

	waitCh := make(chan error, 1)
	go func() {
		wg.Wait()
		waitCh <- cmd.Wait()
	}()

	select {
	case <-ctx.Done():
		cancelKill(cmd, waitCh)
		return nil, ctx.Err()
	case werr := <-waitCh:
		exitCode := 0
		if werr != nil {
			if ee, ok := werr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				return nil, NewOperationError("exec", "process wait failed", werr.Error(), true)
			}
		}
		return &ExecResult{
			Stdout:   stdoutBuf.String(),
			Stderr:   stderrBuf.String(),
			ExitCode: exitCode,
			Duration: time.Since(start),
		}, werr
	}
}

// scanProgressLines 同时以 \n 与 \r 作为行结束（adb 用 \r 刷新进度条）。
func scanProgressLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}
