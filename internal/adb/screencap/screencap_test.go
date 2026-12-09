package screencap

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestStripPrefix(t *testing.T) {
	body := pngMagic + "IHDR-and-pixels"

	// 干净 PNG：无前缀噪声，原样返回。
	got, noise, ok := stripPrefix(body)
	if !ok || got != body || noise != "" {
		t.Fatalf("干净 PNG 应原样返回，got png=%q noise=%q ok=%v", got, noise, ok)
	}

	// 多 display 警告污染前缀：剥掉噪声、保留纯 PNG。
	warn := "[Warning] Multiple displays were found...\n"
	got, noise, ok = stripPrefix(warn + body)
	if !ok || got != body || noise != warn {
		t.Fatalf("应剥掉前缀噪声，got png=%q noise=%q ok=%v", got, noise, ok)
	}

	// 完全不是 PNG：ok=false。
	if _, _, ok := stripPrefix("not a png at all"); ok {
		t.Fatal("无 PNG 魔数应 ok=false")
	}
}

// encodePNG 生成一张测试 PNG；每个像素依次取 colors（循环使用）。
func encodePNG(t *testing.T, w, h int, colors ...color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, colors[(y*w+x)%len(colors)])
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 受保护页面（FLAG_SECURE）截出来是整屏纯黑：必须认得出，才不会把黑图当现场证据留下。
func TestIsSolid(t *testing.T) {
	black := color.NRGBA{0, 0, 0, 255}
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"纯黑 4x4", encodePNG(t, 4, 4, black), true},
		{"纯色 1x1", encodePNG(t, 1, 1, color.NRGBA{200, 10, 10, 255}), true},
		{"两个颜色", encodePNG(t, 4, 4, black, color.NRGBA{255, 255, 255, 255}), false},
		{"只有一个像素不同", encodePNG(t, 2, 2, black, black, black, color.NRGBA{0, 0, 1, 255}), false},
		{"不是 PNG", []byte("not a png"), false},
	}
	for _, c := range cases {
		if got := IsSolid(c.data); got != c.want {
			t.Errorf("%s: IsSolid = %v, want %v", c.name, got, c.want)
		}
	}
}
