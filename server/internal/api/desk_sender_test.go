package api

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestDeskSenderImageBounds(t *testing.T) {
	if senderJPEG(nil) != "" || senderJPEG([]byte("<html>error</html>")) != "" || senderJPEG(make([]byte, 385<<10)) != "" {
		t.Fatal("invalid image accepted")
	}
	for _, size := range []int{96, 513} {
		var raw bytes.Buffer
		if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
			t.Fatal(err)
		}
		result := senderJPEG(raw.Bytes())
		if size == 513 {
			if result != "" {
				t.Fatal("large image")
			}
			continue
		}
		b, err := base64.StdEncoding.DecodeString(result)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width != 96 || cfg.Height != 96 {
			t.Fatal(cfg, err)
		}
	}
}
