//go:build !windows

package adbcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 取消时目标正在 fork（先例：runner 的 kill_race_test）：按进程组杀过去会漏掉取消那一刻正在
// 出世的子进程，它留在原来的进程组里，握着管道不松手，RunCommand / RunStreaming 就一直等
// 不到管道关闭。所以取消之后必须补杀，四条执行路径（捕获输出 / 带 stdin / 逐行流式 / PTY
// 流式）走同一套收尾。
func TestCancelKillsChildrenForkedDuringTheKill(t *testing.T) {
	// 脚本持续 fork 出长活的子进程，fork 了几次之后才把 pid（即进程组号）报出来（先写临时
	// 文件再改名，测试看到的报信一定是完整的）——看到报信就取消，取消必然落在 fork 窗口里。
	const script = `i=0
while [ $i -lt 400 ]; do
  sleep 10 &
  i=$((i+1))
  if [ $i -eq 5 ]; then echo $$ > "%s.tmp" && mv "%s.tmp" "%s"; fi
done
wait
`
	// 每条路径都要真撞上几次才算数：撞上的那一次收尾要等到 killSettleDelay，返回明显偏慢。
	// 撞不上（fork 太快）就换个落点重试，次数有上限，不让测试拖死。
	const wantHits, maxAttempts = 3, 60

	cases := []struct {
		name string
		run  func(ctx context.Context, args []string) error
	}{
		{"RunCommand", func(ctx context.Context, args []string) error {
			_, err := RunCommand(ctx, ExecRequest{Command: "sh", Args: args})
			return err
		}},
		{"RunCommandWithStdin", func(ctx context.Context, args []string) error {
			_, err := RunCommandWithStdin(ctx, ExecRequest{Command: "sh", Args: args}, "ignored")
			return err
		}},
		{"RunStreaming", func(ctx context.Context, args []string) error {
			_, err := RunStreaming(ctx, StreamingRequest{Command: "sh", Args: args, Capture: true})
			return err
		}},
		{"RunStreamingPTY", func(ctx context.Context, args []string) error {
			_, err := RunStreaming(ctx, StreamingRequest{Command: "sh", Args: args, UsePTY: true})
			return err
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			attempts, hits := 0, 0
			for ; attempts < maxAttempts && hits < wantHits; attempts++ {
				attempt := attempts
				marker := filepath.Join(t.TempDir(), "leader")
				args := []string{"-c", fmt.Sprintf(script, marker, marker, marker)}
				ctx, cancel := context.WithCancel(context.Background())

				done := make(chan error, 1)
				go func() { done <- c.run(ctx, args) }()
				waitForFile(t, cancel, marker)
				// 报信之后错开几毫秒再取消，换换落点
				time.Sleep(time.Duration(attempt%20) * time.Millisecond)

				started := time.Now()
				cancel()
				err := <-done
				elapsed := time.Since(started)

				if !errors.Is(err, context.Canceled) {
					t.Fatalf("attempt %d: err = %v, want a cancelled run", attempt, err)
				}
				if elapsed > 5*time.Second {
					t.Fatalf("attempt %d (cancel %dms after the signal): took %v to return; a forked child survived the group kill",
						attempt, attempt%20, elapsed)
				}
				if elapsed >= killSettleDelay/2 {
					hits++
				}
				assertGroupEmpty(t, marker)
			}
			// hits 不到 wantHits 说明本机 fork 太快，这次没覆盖到竞态
			t.Logf("%d 次尝试撞上 %d 次 fork 窗口", attempts, hits)
		})
	}
}

// 正常退出路径的语义不能被上面的修法带偏：命令自己退出了、但留下一个还握着管道的后台子
// 进程时，仍然要等到管道关闭（读到 EOF 为止），照常拿到输出和 exit code。
func TestRunCommandWaitsForPipesOnNormalExit(t *testing.T) {
	// 后台子进程比 killSettleDelay 活得久：取消路径上的等待上限若泄漏到正常路径，
	// 这里就会提前返回并报错
	res, err := RunCommand(context.Background(), ExecRequest{
		Command: "sh", Args: []string{"-c", `sleep 0.6 & echo hi`},
	})
	if err != nil {
		t.Fatalf("意外错误: %v", err)
	}
	if res.Stdout != "hi\n" || res.ExitCode != 0 {
		t.Fatalf("stdout=%q exit=%d", res.Stdout, res.ExitCode)
	}
}

// waitForFile 等脚本报信。等不到说明脚本起不来，取消掉这次运行再判失败。
func waitForFile(t *testing.T, cancel context.CancelFunc, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	t.Fatalf("脚本 5 秒内没有写出 %s", path)
}

// assertGroupEmpty 断言脚本的进程组已经没人了：躲过第一刀的孤儿也要被补杀，不能留在后台
// 把 sleep 睡完。
func assertGroupEmpty(t *testing.T, marker string) {
	t.Helper()
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	leader, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("leader pid file = %q", data)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Kill(-leader, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("取消收尾后进程组 %d 里仍有进程存活（kill: %v）:\n%s", leader, err, groupMembers(leader))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// groupMembers 列出进程组 pgid 里还活着的进程，只用于失败信息。
func groupMembers(pgid int) string {
	out, err := exec.Command("ps", "-axo", "pid,pgid,stat,command").Output()
	if err != nil {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) >= 4 && fields[1] == strconv.Itoa(pgid) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
