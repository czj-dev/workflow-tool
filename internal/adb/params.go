package adb

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// 读屏/触手类 handler 都要「带默认值 + 非法即 INVALID_PARAM」的取参方式，集中在
// OpContext 上，避免各 handler 各写一套解析。取值层只管类型与基本约束，取值范围
// （如滑动比例夹到 0.05–0.8）由各 handler 自己定。

func invalidParam(format string, args ...any) error {
	return NewFailure(CodeInvalidParam, format, args...)
}

// ParamInt 取整数参数：缺失或空白取默认值 def；非整数或小于 min → *Failure{INVALID_PARAM}。
func (op *OpContext) ParamInt(key string, def, min int) (int, error) {
	raw := op.ParamStr(key)
	if raw == "" {
		return def, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min {
		return 0, invalidParam("%s 必须是不小于 %d 的整数，实际为 %q", key, min, raw)
	}
	return value, nil
}

// ParamFloat 取数值参数（整数或小数）：缺失或空白取默认值 def；非数字 → *Failure{INVALID_PARAM}。
func (op *OpContext) ParamFloat(key string, def float64) (float64, error) {
	raw := op.ParamStr(key)
	if raw == "" {
		return def, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, invalidParam("%s 必须是数字，实际为 %q", key, raw)
	}
	return value, nil
}

// ParamSeconds 取以秒为单位（可为小数）的正时长参数：缺失取 def 秒；
// 非数字或非正 → *Failure{INVALID_PARAM}。
func (op *OpContext) ParamSeconds(key string, def float64) (time.Duration, error) {
	value, err := op.ParamFloat(key, def)
	if err != nil {
		return 0, err
	}
	if value <= 0 {
		return 0, invalidParam("%s 必须是大于 0 的秒数，实际为 %q", key, op.ParamStr(key))
	}
	return time.Duration(math.Round(value * float64(time.Second))), nil
}

// ParamTriBool 取三态布尔参数：未设置（缺失、空白或 any）返回 (nil, nil)，表示「不过滤」；
// 其余按 ParseBool 解析（true/false/1/0），无法解析 → *Failure{INVALID_PARAM}。
// ParamBool 缺失与 false 同为 false，表达不了「没设置」。动作卡上这类参数用
// select（any / true / false）而不是开关：开关关掉发的是 false，表达不了「不限」。
func (op *OpContext) ParamTriBool(key string) (*bool, error) {
	raw := op.ParamStr(key)
	if raw == "" || strings.EqualFold(raw, "any") {
		return nil, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, invalidParam("%s 必须是布尔值（true/false），实际为 %q", key, raw)
	}
	return &value, nil
}
