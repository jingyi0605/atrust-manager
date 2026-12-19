package backend

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackoffDelay(t *testing.T) {
	i := &Instance{cfg: ServerConfig{ReconnectDelaySec: 10}}
	want := []time.Duration{10, 20, 40, 80, 160, 300, 300}
	for n, w := range want {
		i.attempt = n
		if got := i.backoffDelay(); got != w*time.Second {
			t.Fatalf("attempt %d: got %v want %v", n, got, w*time.Second)
		}
	}
	// 配置为 0 时按默认 10 秒
	i2 := &Instance{cfg: ServerConfig{}}
	if got := i2.backoffDelay(); got != 10*time.Second {
		t.Fatalf("default delay got %v", got)
	}
}

func TestCaptchaImageDecode(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 300, 150))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	f, err := os.Create(filepath.Join(dir, captchaFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	i := &Instance{dataDir: dir, captchaSeq: 3}
	ci, err := i.CaptchaImage()
	if err != nil {
		t.Fatal(err)
	}
	if ci.Width != 300 || ci.Height != 150 {
		t.Fatalf("dims got %dx%d want 300x150", ci.Width, ci.Height)
	}
	if ci.Mime != "image/png" {
		t.Fatalf("mime got %q", ci.Mime)
	}
	if ci.Seq != 3 || ci.Base64 == "" {
		t.Fatalf("seq/base64 got seq=%d len=%d", ci.Seq, len(ci.Base64))
	}
}
