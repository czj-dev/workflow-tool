package foreground

import (
	"strings"
	"testing"

	"workflow-tool/internal/adb/adbtest"
)

// foreground-info 经真实 runner 跑在假设备上，兜住编排这一层：三段各出一段，Activity 段取
// 第一个 topResumedActivity；某一段失败只发 warning，其余段照常输出。
func TestForegroundInfoReportsSections(t *testing.T) {
	const tree = `<hierarchy rotation="0"><node index="0" class="android.widget.FrameLayout" package="com.tinnove.launcher" bounds="[0,0][1920,1080]"/></hierarchy>`
	const focus = `echo '  mCurrentFocus=Window{72a7495 u0 com.tinnove.wecarnavi}'`
	const dump = `  Display #8 (activities from the recents)
    topResumedActivity=ActivityRecord{868ec37 u0 com.tinnove.launcher/.WallpaperActivity t271}
  Display #0 (activities from the recents)
    topResumedActivity=ActivityRecord{c49d49a u0 com.baidu.che.codriver/.ui.DebugActivity t304}
`
	// dumpsys 按 $5 分流：dumpsys activity activities / dumpsys window displays
	script := adbtest.Script(append([]string{
		"  dumpsys) case \"$5\" in\n    activity) cat <<'DUMP'\n" + dump + "DUMP\n    ;;\n    window) " + focus + " ;;\n  esac ;;",
	}, adbtest.DumpsXML(tree)...)...)
	out := adbtest.Run(t, "foreground-info", script, nil)
	if out.Result.ExitCode != 0 || len(out.Stderr) != 0 {
		t.Fatalf("got %s stderr=%q", out.Brief(), out.Stderr)
	}
	joined := strings.Join(out.Stdout, "\n")
	// Activity 段：多屏取第一个；窗口段
	for _, want := range []string{"前台 Activity", "com.tinnove.launcher/.WallpaperActivity", "焦点窗口", "com.tinnove.wecarnavi"} {
		if !strings.Contains(joined, want) {
			t.Errorf("stdout should mention %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "com.baidu.che.codriver") {
		t.Errorf("Activity 段只报第一个 topResumedActivity:\n%s", joined)
	}
	if out.Trees != 1 {
		t.Errorf("View 树段应发出一帧树，got %d", out.Trees)
	}

	// Activity 段失败只发 warning，其余两段照常：不算整体失败
	failing := adbtest.Script(append([]string{
		`  dumpsys) if [ "$5" = activity ]; then echo "Can't find service: activity" >&2; exit 1; fi; ` + focus + " ;;",
	}, adbtest.DumpsXML(tree)...)...)
	out = adbtest.Run(t, "foreground-info", failing, nil)
	if out.Result.ExitCode != 0 || len(out.Stderr) != 0 {
		t.Fatalf("activity 段失败不应整体失败：got %s stderr=%q", out.Brief(), out.Stderr)
	}
	joined = strings.Join(out.Stdout, "\n")
	for _, want := range []string{"warning: 获取前台 Activity 失败", "焦点窗口"} {
		if !strings.Contains(joined, want) {
			t.Errorf("stdout should mention %q:\n%s", want, joined)
		}
	}
}
