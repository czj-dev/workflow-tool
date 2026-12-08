// Package adbtest 是 adb 域各子包测试共用的夹具：假 adb 脚本、经真实 ADBRunner 跑一次
// operation 并捕获各流输出、加载并运行仓库里的真实动作卡。只被 _test.go 引用，不进二进制。
//
// 读屏/触手 handler 的 OpContext 带未导出字段，域包内也构造不了；这些测试一律经真实
// ADBRunner + 登记表调用，adb 换成一段 POSIX shell 脚本（先例：file 域 list_scan_test）。
package adbtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"workflow-tool/internal/actionrun"
	"workflow-tool/internal/adb"
	"workflow-tool/internal/adb/binary"
	"workflow-tool/internal/registry"
	"workflow-tool/internal/runner"
)

// Script 拼出假 adb 脚本：每个分支形如 `uiautomator) echo … ;;`，按第 4 个参数分流
// （`-s fake shell uiautomator dump …` 的 $4 是 uiautomator，`shell wm size` 是 wm，
// `exec-out screencap -p` 是 screencap），其余参数一律成功空输出。
func Script(branches ...string) string {
	return "case \"$4\" in\n" + strings.Join(branches, "\n") + "\n  *) exit 0 ;;\nesac"
}

// DumpFixture 取自车机 uiautomator dump 的形态（属性结构与真机一致，内容裁剪）：
// 装饰容器、文本、按钮、输入框、列表，以及各种该被去噪/裁剪的边界节点。
const DumpFixture = `<hierarchy rotation="0">
  <node index="0" class="android.widget.FrameLayout" package="com.baidu.che.codriver" resource-id="com.baidu.che.codriver:id/root" bounds="[0,0][1920,1080]">
    <node index="0" class="android.widget.FrameLayout" bounds="[0,0][1920,1080]">
      <node index="0" class="android.widget.TextView" text="  PHONELINK " resource-id="com.baidu.che.codriver:id/title" bounds="[40,60][600,160]"/>
      <node index="1" class="android.widget.Button" text="设置" clickable="true" bounds="[1600,60][1880,160]"/>
      <node index="2" class="android.widget.EditText" resource-id="com.baidu.che.codriver:id/edit" focusable="true" focused="true" bounds="[40,200][1200,300]"/>
      <node index="3" class="androidx.recyclerview.widget.RecyclerView" scrollable="true" bounds="[0,320][1920,1080]">
        <node index="0" class="android.widget.TextView" text="系统设置" bounds="[40,340][600,440]"/>
        <node index="1" class="android.widget.ImageButton" content-desc="返回" clickable="true" bounds="[1700,340][1860,500]"/>
        <node index="2" class="android.widget.TextView" text="半露出" bounds="[1820,520][2020,620]"/>
        <node index="3" class="android.widget.TextView" text="左侧半露" bounds="[-100,640][100,740]"/>
        <node index="4" class="android.widget.TextView" text="屏外" bounds="[0,2000][400,2100]"/>
        <node index="5" class="android.widget.TextView" text="零宽" bounds="[0,800][0,900]"/>
        <node index="6" class="android.widget.TextView" text="不可见" visible-to-user="false" bounds="[0,950][400,1000]"/>
        <node index="7" class="android.widget.CheckBox" text="记住我" clickable="true" checked="true" bounds="[40,1020][400,1070]"/>
      </node>
    </node>
  </node>
</hierarchy>`

// DumpsXML 是「uiautomator dump 成功、cat 回放 xmlData」的两个分支。
func DumpsXML(xmlData string) []string {
	return []string{
		`  uiautomator) echo "UI hierchary dumped to: /sdcard/window_dump.xml" ;;`,
		"  cat) cat <<'XML'\n" + xmlData + "\nXML\n  ;;",
	}
}

// DumpScript 是只会读屏的假 adb；wmSize 非空时再应答 wm size（视口回退用）。
func DumpScript(xmlData, wmSize string) string {
	branches := DumpsXML(xmlData)
	if wmSize != "" {
		branches = append(branches, "  wm) printf '"+strings.ReplaceAll(wmSize, "\n", `\n`)+"' ;;")
	}
	return Script(branches...)
}

// ADBPath 把假 adb 脚本落到临时文件，返回路径（供 ResolvePaths 注入）。
func ADBPath(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake adb uses a POSIX shell")
	}
	filename := filepath.Join(t.TempDir(), "adb")
	if err := os.WriteFile(filename, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return filename
}

// Runner 构造一个把 adb 指向假脚本的 ADBRunner（operation 即被测的域操作）。
func Runner(t *testing.T, operation, script string) *adb.ADBRunner {
	t.Helper()
	path := ADBPath(t, script)
	return &adb.ADBRunner{
		Operation: operation, Timeout: 10 * time.Second,
		ResolvePaths: func() binary.Paths { return binary.Paths{Adb: path} },
	}
}

// WithSerial 补上设备 serial：dev 为 nil 时 runner 透传 paramSerial。
func WithSerial(params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	params["ADB_SERIAL"] = "fake"
	return params
}

// Output 是一次运行回传的东西：产物与各流上收到的行（树帧已解码）。
type Output struct {
	Result   runner.Result
	Frame    adb.TreeFrame
	Trees    int
	Stdout   []string
	Stderr   []string
	Progress []string
}

// Run 经真实 runner 执行一次 operation，script 即假 adb 的行为。
func Run(t *testing.T, operation, script string, params map[string]any) Output {
	t.Helper()
	return Capture(t, Runner(t, operation, script), WithSerial(params))
}

// Capture 跑一个 runner，回传产物与各流上收到的行（树帧已解码）。
func Capture(t *testing.T, r runner.Runner, params map[string]any) Output {
	t.Helper()
	return CaptureCtx(t, r, context.Background(), params)
}

// CaptureCtx 同 Capture，ctx 由调用方给（用户取消这类要自己掐 ctx 的用例）。
func CaptureCtx(t *testing.T, r runner.Runner, ctx context.Context, params map[string]any) Output {
	t.Helper()
	out := Output{}
	out.Result = r.Run(ctx, params, func(stream, line string) {
		switch stream {
		case "tree":
			out.Trees++
			if err := json.Unmarshal([]byte(line), &out.Frame); err != nil {
				t.Errorf("invalid tree frame: %v", err)
			}
		case "stdout":
			out.Stdout = append(out.Stdout, line)
		case "stderr":
			out.Stderr = append(out.Stderr, line)
		case "progress":
			out.Progress = append(out.Progress, line)
		}
	})
	return out
}

// Brief 是失败信息里的一份摘要：退出码、结果码、原因与 stderr，不展开 elements 大 JSON。
func (o Output) Brief() string {
	return fmt.Sprintf("exit=%d code=%q message=%q screenshot_path=%q stderr=%q",
		o.Result.ExitCode, o.Result.Outputs["code"], o.Result.Outputs["message"],
		o.Result.Outputs["screenshot_path"], o.Stderr)
}

// LoadCard 加载仓库里真实的 actions/ 目录，取出一张动作卡。卡片没加载成功时直接判失败，
// 并带上 actions/ 的全部加载错误。
func LoadCard(t *testing.T, id string) registry.LoadedAction {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	reg := registry.Load(filepath.Join(root, "actions"), root)
	la, ok := reg.Actions[id]
	if !ok {
		var problems []string
		for _, e := range reg.Errors {
			problems = append(problems, e.File+": "+e.Error)
		}
		t.Fatalf("动作卡 %s 没有加载成功；actions/ 的加载错误：%v", id, problems)
	}
	return la
}

// CardDefaults 是「表单预填后不改直接运行」时的参数：卡片声明的默认值。
func CardDefaults(la registry.LoadedAction) map[string]any {
	params := map[string]any{"ADB_SERIAL": "fake"}
	for _, spec := range la.Def.Params {
		if spec.Default != "" {
			params[spec.ID] = spec.Default
		}
	}
	return params
}

// PresetParams 是「双击预设直接运行」时的参数：只带预设值，其余取 handler 默认。
func PresetParams(values map[string]string) map[string]any {
	params := map[string]any{"ADB_SERIAL": "fake"}
	for k, v := range values {
		params[k] = v
	}
	return params
}

// RunCard 按卡片定义构造 runner（GUI 直跑与 workflow action step 共用的构造入口
// actionrun.Build）并在假 adb 上执行：卡片里的 operation、参数名与预设值要真能驱动 handler。
func RunCard(t *testing.T, la registry.LoadedAction, script string, params map[string]any) Output {
	t.Helper()
	path := ADBPath(t, script)
	r, err := actionrun.Build(context.Background(), la, actionrun.Deps{
		ADBPaths: func() binary.Paths { return binary.Paths{Adb: path} },
	}, actionrun.Options{Params: params})
	if err != nil {
		t.Fatal(err)
	}
	return Capture(t, r, params)
}

// PNG 生成一张 w×h 的 PNG（假 adb 用它回放截屏结果）。画面故意不是纯色：整屏纯色会被
// 当成受保护页面 / 熄屏拒收，成功的用例得用有内容的图。
func PNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), A: 255})
		}
	}
	return encodePNG(t, img)
}

// SolidPNG 生成一张整屏同色的 PNG（受保护页面 / 熄屏时 screencap 的样子）。
func SolidPNG(t *testing.T, size int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < size*size; i++ {
		img.SetNRGBA(i%size, i/size, c)
	}
	return encodePNG(t, img)
}

func encodePNG(t *testing.T, img *image.NRGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Octal 把字节串转成 POSIX sh printf 的八进制转义形式，脚本里原样回放二进制。
func Octal(data []byte) string {
	var sb strings.Builder
	const digits = "01234567"
	for _, b := range data {
		sb.WriteByte('\\')
		sb.WriteByte(digits[b>>6])
		sb.WriteByte(digits[(b>>3)&7])
		sb.WriteByte(digits[b&7])
	}
	return sb.String()
}
