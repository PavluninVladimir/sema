package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func writeFrame(t *testing.T, dir, name string, frame image.Image) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, frame); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestStrictPixels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*image.NRGBA)
		count  int
		rect   image.Rectangle
	}{
		{"same", func(*image.NRGBA) {}, 0, image.Rectangle{}},
		{"one channel", func(i *image.NRGBA) { i.Pix[0]++ }, 1, image.Rect(0, 0, 1, 1)},
		{"last alpha", func(i *image.NRGBA) { i.Pix[len(i.Pix)-1]-- }, 1, image.Rect(2, 1, 3, 2)},
		{"one pixel shift", func(i *image.NRGBA) { i.SetNRGBA(2, 1, i.NRGBAAt(1, 1)); i.SetNRGBA(1, 1, color.NRGBA{}) }, 2, image.Rect(1, 1, 3, 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, out := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "report")
			frame := image.NewNRGBA(image.Rect(0, 0, 3, 2))
			frame.SetNRGBA(1, 1, color.NRGBA{255, 0, 0, 255})
			frame.SetNRGBA(2, 1, color.NRGBA{0, 0, 0, 255})
			writeFrame(t, a, "case.png", frame)
			tc.change(frame)
			writeFrame(t, b, "case.png", frame)
			r, err := run(a, b, out, 0)
			if (err != nil) != (tc.count > 0) || len(r.Cases) != 1 || r.Cases[0].Pixels != tc.count || r.Cases[0].Bounds != tc.rect {
				t.Fatalf("%+v %v", r, err)
			}
			if tc.count > 0 {
				for _, name := range []string{"report.json", "case.png/diff.png", "case.png/expected.png", "case.png/actual.png"} {
					if _, err := os.Stat(filepath.Join(out, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestRejectInvalidInputs(t *testing.T) {
	for _, kind := range []string{"empty", "missing", "extra", "bad PNG", "preview", "duplicate instead of missing", "same directory"} {
		t.Run(kind, func(t *testing.T) {
			a, b, out := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "report")
			img := image.NewNRGBA(image.Rect(0, 0, 390, 844))
			if kind != "empty" {
				writeFrame(t, a, "001-mobile.png", img)
			}
			switch kind {
			case "extra":
				writeFrame(t, b, "001-mobile.png", img)
				writeFrame(t, b, "other.png", img)
			case "bad PNG":
				if err := os.WriteFile(filepath.Join(b, "001-mobile.png"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "preview":
				writeFrame(t, b, "001-mobile.png", image.NewNRGBA(image.Rect(0, 0, 585, 1266)))
			case "duplicate instead of missing":
				writeFrame(t, a, "001-desktop.png", img)
				writeFrame(t, b, "001-desktop.png", img)
				writeFrame(t, b, "copy.png", img)
			case "same directory":
				b = a
			}
			if _, err := run(a, b, out, 0); err == nil {
				t.Fatal("expected failure")
			}
		})
	}
}

func TestRequiredPairs(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	frame := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for _, dir := range []string{a, b} {
		writeFrame(t, dir, "001-desktop.png", frame)
	}
	r, err := run(a, b, filepath.Join(t.TempDir(), "partial"), 1)
	if err == nil || r.Failed != 1 || len(r.Cases) != 2 || r.Cases[1].Name != "001-mobile.png" {
		t.Fatalf("missing pair: %+v %v", r, err)
	}
	for _, dir := range []string{a, b} {
		writeFrame(t, dir, "001-mobile.png", frame)
	}
	r, err = run(a, b, filepath.Join(t.TempDir(), "complete"), 1)
	if err != nil || r.Failed != 0 || len(r.Cases) != 2 {
		t.Fatalf("complete pair: %+v %v", r, err)
	}
}
