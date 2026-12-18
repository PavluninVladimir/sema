// Проверка PNG без допуска. На вход подаются только синтетические данные стенда.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type result struct {
	Name        string          `json:"name"`
	ExpectedSHA string          `json:"expectedSHA256,omitempty"`
	ActualSHA   string          `json:"actualSHA256,omitempty"`
	Pixels      int             `json:"differentPixels"`
	Bounds      image.Rectangle `json:"bounds"`
	Error       string          `json:"error,omitempty"`
}
type report struct {
	Commit string   `json:"commit,omitempty"`
	Failed int      `json:"failed"`
	Cases  []result `json:"cases"`
}

func main() {
	a := flag.String("expected", "", "каталог эталонов")
	b := flag.String("actual", "", "каталог снимков")
	out := flag.String("out", "", "новый каталог отчёта")
	pairs := flag.Int("pairs", 0, "потребовать пары 001-desktop.png, 001-mobile.png и т. д. до указанного номера")
	flag.Parse()
	if *a == "" || *b == "" || *out == "" || *pairs < 0 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	r, err := run(*a, *b, *out, *pairs)
	fmt.Printf("Кадров %d, ошибок %d\n", len(r.Cases), r.Failed)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(a, b, out string, pairs int) (report, error) {
	r := report{Commit: os.Getenv("GITHUB_SHA")}
	files := map[string]bool{}
	if pairs > 0 {
		for n := 1; n <= pairs; n++ {
			for _, profile := range []string{"desktop", "mobile"} {
				files[fmt.Sprintf("%03d-%s.png", n, profile)] = true
			}
		}
	}
	var first os.FileInfo
	for _, dir := range []string{a, b} {
		info, err := os.Stat(dir)
		if err != nil {
			return r, err
		}
		if first != nil && os.SameFile(info, first) {
			return r, errors.New("совпали каталоги эталонов и снимков")
		}
		first = info
		list, err := os.ReadDir(dir)
		if err != nil {
			return r, err
		}
		for _, f := range list {
			if !strings.HasSuffix(f.Name(), ".png") {
				continue
			}
			if !f.Type().IsRegular() {
				return r, fmt.Errorf("ожидался обычный файл %s", f.Name())
			}
			files[f.Name()] = files[f.Name()] || (pairs == 0 && dir == a)
		}
	}
	if len(files) == 0 {
		return r, errors.New("нет эталонов")
	}
	if err := os.Mkdir(out, 0700); err != nil {
		return r, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c := result{Name: name}
		if !files[name] {
			c.Error = "лишний кадр"
		} else if err := compare(&c, a, b, out); err != nil {
			c.Error = err.Error()
		}
		if c.Error != "" {
			r.Failed++
		}
		r.Cases = append(r.Cases, c)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return r, err
	}
	if err = os.WriteFile(filepath.Join(out, "report.json"), data, 0600); err != nil {
		return r, err
	}
	if r.Failed != 0 {
		return r, errors.New("проверка не пройдена, см. report.json")
	}
	return r, nil
}

// Для прозрачных пикселей нельзя проходить через RGBA с умножением на альфа-канал.
func pixel(i image.Image, x, y int) color.NRGBA64 {
	switch frame := i.(type) {
	case *image.NRGBA:
		return expand(frame.NRGBAAt(x, y))
	case *image.RGBA:
		// Декодер PNG возвращает RGBA для непрозрачного RGB.
		return expand(color.NRGBA(frame.RGBAAt(x, y)))
	}
	switch p := i.At(x, y).(type) {
	case color.NRGBA:
		return expand(p)
	case color.NRGBA64:
		return p
	default:
		return color.NRGBA64Model.Convert(p).(color.NRGBA64)
	}
}

func expand(p color.NRGBA) color.NRGBA64 {
	return color.NRGBA64{R: uint16(p.R) * 257, G: uint16(p.G) * 257, B: uint16(p.B) * 257, A: uint16(p.A) * 257}
}

func compare(c *result, a, b, out string) error {
	var frames [2]image.Image
	var raw [2][]byte
	for j, dir := range []string{a, b} {
		data, err := os.ReadFile(filepath.Join(dir, c.Name))
		if err != nil {
			return fmt.Errorf("%s: %w", []string{"эталон", "снимок"}[j], err)
		}
		raw[j] = data
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		if j == 0 {
			c.ExpectedSHA = hash
		} else {
			c.ActualSHA = hash
		}
		frames[j], err = png.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("%s: %w", []string{"эталон", "снимок"}[j], err)
		}
	}
	bounds := frames[0].Bounds()
	if bounds != frames[1].Bounds() {
		return fmt.Errorf("размер эталона %v, снимка %v", bounds.Size(), frames[1].Bounds().Size())
	}
	var diff *image.NRGBA
	for y := 0; y < bounds.Dy(); y++ {
		for x := 0; x < bounds.Dx(); x++ {
			if pixel(frames[0], x, y) == pixel(frames[1], x, y) {
				continue
			}
			if diff == nil {
				diff = image.NewNRGBA(bounds)
			}
			diff.SetNRGBA(x, y, color.NRGBA{255, 0, 85, 255})
			c.Pixels++
			c.Bounds = c.Bounds.Union(image.Rect(x, y, x+1, y+1))
		}
	}
	if c.Pixels == 0 {
		return nil
	}
	dir := filepath.Join(out, c.Name)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for j, name := range []string{"expected.png", "actual.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), raw[j], 0600); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, diff); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "diff.png"), buf.Bytes(), 0600); err != nil {
		return err
	}
	return fmt.Errorf("отличающихся пикселей %d, область %v", c.Pixels, c.Bounds)
}
