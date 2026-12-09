package screen

import (
	"os"
	"testing"

	"workflow-tool/internal/adb/adbtest"
)

// 动作卡接线：加载仓库里真实的 actions/ 目录，把卡片经 actionrun.Build（GUI 直跑与
// workflow action step 共用的构造入口）跑在假 adb 上——卡片里的 operation、参数名与
// 预设值要真能驱动 handler（先例：api 包的 android_build_workflow_test）。

func TestReadScreenCard(t *testing.T) {
	la := adbtest.LoadCard(t, "ui-android-read-screen")
	if la.Def.Command.Adb.Operation != "read-screen" || la.Def.HMI == nil || la.Def.HMI.Tree == nil {
		t.Fatalf("读屏卡应走 read-screen 并声明 hmi.tree：operation=%q hmi=%+v", la.Def.Command.Adb.Operation, la.Def.HMI)
	}
	script := screenshotScript(adbtest.PNG(t, 4, 4))

	// 表单默认值直接运行：读出全部元素，不截屏
	out := adbtest.RunCard(t, la, script, adbtest.CardDefaults(la))
	if out.Result.ExitCode != 0 || out.Result.Outputs["code"] != "OK" || out.Trees != 1 || out.Result.Outputs["element_count"] != "9" {
		t.Fatalf("默认参数：got %s trees=%d element_count=%q", out.Brief(), out.Trees, out.Result.Outputs["element_count"])
	}
	if _, has := out.Result.Outputs["screenshot_path"]; has {
		t.Errorf("默认不截屏，不该有 screenshot_path")
	}

	// 每个预设都能直接运行（双击预设 = 只带预设值起跑），结果与预设名相符
	// 夹具里部分露出的两个元素都是纯文本，所以「屏幕内可交互」与「仅可交互」同为 5 个
	wantCount := map[string]string{"全部元素": "9", "仅可交互": "5", "屏幕内可交互": "5", "读屏并截图": "9"}
	for _, p := range la.Def.Presets {
		out := adbtest.RunCard(t, la, script, adbtest.PresetParams(p.Values))
		if out.Result.ExitCode != 0 || out.Result.Outputs["code"] != "OK" {
			t.Errorf("预设「%s」：got %s", p.Name, out.Brief())
			continue
		}
		if got := out.Result.Outputs["element_count"]; got != wantCount[p.Name] {
			t.Errorf("预设「%s」：element_count = %q, want %q", p.Name, got, wantCount[p.Name])
		}
		if p.Name == "读屏并截图" {
			path := out.Result.Outputs["screenshot_path"]
			if path == "" {
				t.Errorf("预设「%s」：应输出 screenshot_path", p.Name)
			} else if err := os.Remove(path); err != nil {
				t.Errorf("截图文件应已落盘：%v", err)
			}
		}
		delete(wantCount, p.Name)
	}
	for name := range wantCount {
		t.Errorf("读屏卡缺少预设「%s」", name)
	}
}

func TestFindElementsCard(t *testing.T) {
	la := adbtest.LoadCard(t, "ui-android-find-elements")
	if la.Def.Command.Adb.Operation != "find-elements" || la.Def.HMI == nil || la.Def.HMI.Tree == nil {
		t.Fatalf("查找卡应走 find-elements 并声明 hmi.tree：operation=%q hmi=%+v", la.Def.Command.Adb.Operation, la.Def.HMI)
	}
	script := adbtest.DumpScript(adbtest.DumpFixture, "")

	// 条件默认「不限」：表单默认值直接运行即匹配屏幕上全部元素
	out := adbtest.RunCard(t, la, script, adbtest.CardDefaults(la))
	if out.Result.ExitCode != 0 || out.Result.Outputs["code"] != "OK" || out.Result.Outputs["matched_count"] != "9" || out.Trees != 1 {
		t.Fatalf("默认参数：got %s trees=%d", out.Brief(), out.Trees)
	}

	// 预设直接运行：命中数与目标坐标要能直接喂给点击类动作
	cases := []struct {
		name, count, target, x, y string
	}{
		{"可点击的元素", "3", "el_02", "1740", "110"},
		{"输入框", "1", "el_03", "620", "250"},
	}
	for _, c := range cases {
		var values map[string]string
		for _, p := range la.Def.Presets {
			if p.Name == c.name {
				values = p.Values
			}
		}
		if values == nil {
			t.Errorf("查找卡缺少预设「%s」", c.name)
			continue
		}
		out := adbtest.RunCard(t, la, script, adbtest.PresetParams(values))
		o := out.Result.Outputs
		if out.Result.ExitCode != 0 || o["matched_count"] != c.count || o["target_id"] != c.target || o["target_x"] != c.x || o["target_y"] != c.y {
			t.Errorf("预设「%s」：got %s target=%s,%s id=%s matched=%s", c.name, out.Brief(), o["target_x"], o["target_y"], o["target_id"], o["matched_count"])
		}
	}

	// 三态下拉选「false」是显式条件「必须不可点击」，不是不限
	out = adbtest.RunCard(t, la, script, adbtest.PresetParams(map[string]string{"CLICKABLE": "false"}))
	if out.Result.Outputs["code"] != "OK" || out.Result.Outputs["matched_count"] != "6" {
		t.Errorf("CLICKABLE=false：got %s", out.Brief())
	}
}
