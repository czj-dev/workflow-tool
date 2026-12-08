// Package screencap 是截屏采集：screenshot 操作与读屏/触手的失败留证共用同一份。
package screencap

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"

	"workflow-tool/internal/adb"
	"workflow-tool/internal/adbcore"
)

// pngMagic 是 PNG 文件签名（8 字节）。screencap 在多 display 设备上会把
// "[Warning] Multiple displays were found..." 这类提示打到 stdout，混在 PNG 字节前面，
// 直接落盘会污染文件头导致图片无法解析。落盘前定位魔数、剥掉前置噪声即可。
const pngMagic = "\x89PNG\r\n\x1a\n"

// Capture 执行 `adb exec-out screencap -p`，返回纯 PNG 字节与被剥掉的前置噪声。
// displayID 非空时加 -d 指定截哪块屏（多屏设备用）。
//
// PNG 字节经 adbcore 的 string 缓冲原样流转（Go string 是任意字节序列），调用方
// os.WriteFile 还原成文件。失败返回可直接交回的 OpResult（nil 表示成功）：
// ctx 结束 / 输出不是 PNG 沿用既有 -1 语义，screencap 非零退出原样透出其退出码。
func Capture(op *adb.OpContext, displayID string) (pngData, noise string, fail *adb.OpResult) {
	args := []string{"exec-out", "screencap", "-p"}
	if displayID != "" {
		args = append(args, "-d", displayID)
	}

	res, err := adbcore.RunCommand(op.Ctx, op.Adb(args...))
	if res == nil {
		return "", "", &adb.OpResult{ExitCode: -1, Err: err, Stderr: err.Error()}
	}
	if res.ExitCode != 0 {
		op.EmitStderr(res.Stderr)
		return "", "", &adb.OpResult{
			ExitCode: res.ExitCode,
			Stderr:   res.Stderr,
			Err:      adbcore.NewOperationError(op.Operation, "Failed to capture screenshot", res.Stderr, true),
		}
	}

	// 剥掉 PNG 魔数之前的任何噪声（多 display 警告等）；找不到魔数说明输出根本不是 PNG。
	pngData, noise, ok := stripPrefix(res.Stdout)
	if !ok {
		return "", "", &adb.OpResult{
			ExitCode: -1, Stderr: res.Stderr,
			Err: adbcore.NewOperationError(op.Operation, "screencap output is not a valid PNG", res.Stderr, true),
		}
	}
	return pngData, noise, nil
}

// stripPrefix 定位 PNG 魔数、剥掉其前的噪声。
// 返回 (纯 PNG 字节, 被剥掉的前缀噪声, 是否含合法 PNG 魔数)。
func stripPrefix(raw string) (pngData, noise string, ok bool) {
	idx := strings.Index(raw, pngMagic)
	if idx < 0 {
		return "", "", false
	}
	return raw[idx:], raw[:idx], true
}

// IsSolid 判断 PNG 是否整屏同一个颜色。受保护页面（FLAG_SECURE）截出来是整屏
// 纯黑，没有留证价值——调用方据此不留文件。解码失败按「非纯色」处理，交由别处报错。
func IsSolid(pngData []byte) bool {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return false
	}
	b := img.Bounds()
	var first color.Color
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.At(x, y)
			if first == nil {
				first = c
			} else if c != first {
				return false
			}
		}
	}
	return first != nil
}
