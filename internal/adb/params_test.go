package adb

import (
	"errors"
	"testing"
	"time"
)

func TestParamInt(t *testing.T) {
	op := &OpContext{Params: map[string]any{
		"STR": "3", "NUM": 2, "ZERO": "0", "BAD": "abc", "NEG": -1, "FLOAT": "1.5", "BLANK": "  ",
	}}
	cases := []struct {
		key  string
		want int
		err  bool
	}{
		{"STR", 3, false},
		{"NUM", 2, false}, // YAML 里直接写数字
		{"BLANK", 1, false},
		{"MISSING", 1, false},
		{"ZERO", 0, true}, // 小于下限
		{"NEG", 0, true},
		{"BAD", 0, true},
		{"FLOAT", 0, true},
	}
	for _, c := range cases {
		got, err := op.ParamInt(c.key, 1, 1)
		if c.err {
			var f *Failure
			if !errors.As(err, &f) || f.Code != CodeInvalidParam {
				t.Errorf("%s: err = %v, want INVALID_PARAM", c.key, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %d, %v; want %d", c.key, got, err, c.want)
		}
	}
}

func TestParamSeconds(t *testing.T) {
	op := &OpContext{Params: map[string]any{
		"FRAC": "0.25", "INT": 2, "ZERO": "0", "NEG": "-1", "BAD": "soon", "BLANK": " ",
	}}
	cases := []struct {
		key  string
		want time.Duration
		err  bool
	}{
		{"FRAC", 250 * time.Millisecond, false},
		{"INT", 2 * time.Second, false},
		{"BLANK", 5 * time.Second, false},
		{"MISSING", 5 * time.Second, false},
		{"ZERO", 0, true},
		{"NEG", 0, true},
		{"BAD", 0, true},
	}
	for _, c := range cases {
		got, err := op.ParamSeconds(c.key, 5)
		if c.err {
			var f *Failure
			if !errors.As(err, &f) || f.Code != CodeInvalidParam {
				t.Errorf("%s: err = %v, want INVALID_PARAM", c.key, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %s, %v; want %s", c.key, got, err, c.want)
		}
	}
}

// 取值层只管「是不是数字」；取值范围（如滑动比例夹到 0.05–0.8）由各 handler 自己定。
func TestParamFloat(t *testing.T) {
	op := &OpContext{Params: map[string]any{
		"OK": "0.3", "NUM": 1, "NEG": "-0.1", "BAD": "half",
	}}
	for key, want := range map[string]float64{"OK": 0.3, "NUM": 1, "NEG": -0.1, "MISSING": 0.5} {
		if got, err := op.ParamFloat(key, 0.5); err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %v", key, got, err, want)
		}
	}
	if _, err := op.ParamFloat("BAD", 0.5); err == nil {
		t.Error("BAD: expected error")
	} else {
		var f *Failure
		if !errors.As(err, &f) || f.Code != CodeInvalidParam {
			t.Errorf("BAD: err = %v, want INVALID_PARAM", err)
		}
	}
}

func TestParamTriBool(t *testing.T) {
	op := &OpContext{Params: map[string]any{
		"TRUE": "true", "FALSE": "false", "BOOL": true, "BAD": "yes", "BLANK": " ", "ANY": "any",
	}}
	// 动作卡的三态下拉（any / true / false）：any 与留空同义，都表示不过滤
	for _, key := range []string{"MISSING", "BLANK", "ANY"} {
		if v, err := op.ParamTriBool(key); err != nil || v != nil {
			t.Errorf("%s: got %v, %v; want nil", key, v, err)
		}
	}
	for key, want := range map[string]bool{"TRUE": true, "FALSE": false, "BOOL": true} {
		v, err := op.ParamTriBool(key)
		if err != nil || v == nil || *v != want {
			t.Errorf("%s: got %v, %v; want %v", key, v, err, want)
		}
	}
	if _, err := op.ParamTriBool("BAD"); err == nil {
		t.Error("BAD: expected error")
	} else {
		var f *Failure
		if !errors.As(err, &f) || f.Code != CodeInvalidParam {
			t.Errorf("BAD: err = %v, want INVALID_PARAM", err)
		}
	}
}
