package screencap

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"workflow-tool/internal/adb"
)

// ErrSolid 表示截到的是整屏纯色图：受保护页面（FLAG_SECURE）或熄屏，没有留证价值。
// Save 不为它留文件，原样交给调用方决定怎么收口：留证只在原因里注明，读屏的截图
// 降级为仅节点摘要——它说的不是「截屏坏了」，不该占着 SCREENSHOT_FAILED。
var ErrSolid = errors.New("截图是整屏纯色（受保护页面 FLAG_SECURE 或屏幕未点亮），没有留证价值")

// Save 截屏并落盘，返回文件路径。落盘位置三级回退：
//  1. OUTPUT_PATH 参数：显式文件路径，原样使用（所在目录不存在算失败，不擅自创建）；
//  2. OUTPUT_DIR 参数（通常是全局配置）：其下的 screenshot-<CURRENT_TIME>.png，目录不存在则创建；
//  3. 都没有：系统临时目录下的 screenshot-<毫秒时间戳>.png。
//
// 纯色图不留文件，返回 ErrSolid。其余失败返回 *adb.Failure（SCREENSHOT_FAILED）；ctx 结束
// （用户取消 / 超时）原样返回 ctx 错误——调用方经 OpContext.Result 收口即可。
func Save(op *adb.OpContext) (string, error) {
	// Capture 会把 adb 的原始 stderr 透传给前端；这里失败原因统一收口成一行，不重复输出。
	quiet := *op
	quiet.Emit = nil
	pngData, _, fail := Capture(&quiet, "")
	if fail != nil {
		if ctxErr := op.Ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", adb.NewFailure(adb.CodeScreenshotFailed, "截图失败: %v", fail.Err)
	}
	if IsSolid([]byte(pngData)) {
		return "", ErrSolid
	}

	path, err := targetPath(op)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(pngData), 0o644); err != nil {
		return "", adb.NewFailure(adb.CodeScreenshotFailed, "写入截图失败: %v", err)
	}
	return path, nil
}

func targetPath(op *adb.OpContext) (string, error) {
	if path := op.ParamStr("OUTPUT_PATH"); path != "" {
		return path, nil
	}
	name := "screenshot-" + timestamp(op) + ".png"
	if dir := op.ParamStr("OUTPUT_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", adb.NewFailure(adb.CodeScreenshotFailed, "创建截图目录失败: %v", err)
		}
		return filepath.Join(dir, name), nil
	}
	return filepath.Join(os.TempDir(), name), nil
}

// timestamp 取文件名用的毫秒时间戳：优先内置变量 CURRENT_TIME（与用户在动作参数里写
// ${CURRENT_TIME} 得到的是同一个值），没有内置变量解析器时取当前时间。
func timestamp(op *adb.OpContext) string {
	if op.Builtin != nil {
		if value, ok := op.Builtin.Resolve(op.Ctx, "CURRENT_TIME"); ok && value != "" {
			return value
		}
	}
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}
