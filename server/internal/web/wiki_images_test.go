package web

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

func wikiImageFixture(t *testing.T, mime string, width, height int) string {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, width, height))
	var b bytes.Buffer
	encode := png.Encode
	if mime == "jpeg" {
		encode = func(out io.Writer, img image.Image) error { return jpeg.Encode(out, img, nil) }
	}
	if err := encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/" + mime + ";base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestWikiInlineJPEGAndPNG(t *testing.T) {
	jpegURL := wikiImageFixture(t, "jpeg", 14, 11)
	pngURL := wikiImageFixture(t, "png", 8, 6)
	body := fmt.Sprintf("Инструкция\n\n![Шаг 1](%s)\n![Шаг 2](%s)\n![Шаг 3](%s)\n", jpegURL, pngURL, jpegURL)
	got := string(wikiMarkdown(body))
	if strings.Count(got, `<img class="wiki-inline-image"`) != 3 {
		t.Fatalf("ожидались три изображения: %.200s", got)
	}
	for _, want := range []string{
		`src="` + jpegURL + `"`, `src="` + pngURL + `"`,
		`alt="Шаг 2" width="8" height="6"`, `alt="Шаг 3" width="14" height="11"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("нет атрибута %q", want)
		}
	}
}

func TestWikiImagesRejectExternalAndInvalidData(t *testing.T) {
	badHeader := strings.Replace(wikiImageFixture(t, "png", 1, 1), "image/png", "image/jpeg", 1)
	for _, url := range []string{
		"https://example.invalid/track.gif",
		"/files/unknown.png",
		"data:image/svg+xml;base64,PHN2Zy8+",
		"data:image/jpeg;base64,AAAA",
		"data:image/png;base64," + strings.Repeat("A", base64.StdEncoding.EncodedLen(wikiImageMaxBytes)+4),
		badHeader,
		wikiImageFixture(t, "png", wikiImageMaxSide+1, 1),
	} {
		got := string(wikiMarkdown("![Подпись](" + url + ")"))
		if strings.Contains(got, "<img") || strings.Contains(got, url) || !strings.Contains(got, "Подпись") {
			t.Fatalf("небезопасная разметка для %.80s: %.150s", url, got)
		}
	}
	got := string(wikiMarkdown(`<img src="https://example.invalid/counter.png" onload="alert(1)">`))
	if strings.Contains(got, "<img") {
		t.Fatalf("неожиданный активный HTML: %s", got)
	}
	url := wikiImageFixture(t, "png", 1, 1)
	got = string(wikiMarkdown(`![&quot; &amp;](` + url + ")"))
	if !strings.Contains(got, `alt="&#34; &amp;"`) {
		t.Fatalf("подпись не экранирована: %.200s", got)
	}
}

func TestWikiRowDoesNotSendImageDataInSnippet(t *testing.T) {
	url := wikiImageFixture(t, "png", 1, 1)
	caption := "До\n![Снимок](" + url + ")\nПосле"
	for _, row := range []Block{
		{Kind: "строка", Name: "Инструкция", GoTo: "tasks:personal~wiki:view:example", Caption: caption},
		{Kind: "строка", Name: "Инструкция", Buttons: []Button{{Action: "$goto", Target: "tasks:personal~wiki:view:example"}}, Caption: caption},
	} {
		got := buildBlock(t, row)
		if strings.Contains(got, "base64") || strings.Contains(got, url) || !strings.Contains(got, "До\nСнимок\nПосле") {
			t.Fatalf("неверный анонс: %.400s", got)
		}
	}
}

func TestWikiInlineImagesHavePageBudget(t *testing.T) {
	url := wikiImageFixture(t, "png", 1, 1)
	body := strings.Repeat("![Кадр]("+url+")\n", wikiImageMaxCount+2)
	if got := strings.Count(string(wikiMarkdown(body)), `<img class="wiki-inline-image"`); got != wikiImageMaxCount {
		t.Fatalf("выведено %d изображений, ожидалось %d", got, wikiImageMaxCount)
	}
	for _, remaining := range []int{0, 1, -1} {
		if _, _, _, _, size := decodeWikiImage(url, remaining); size != 0 {
			t.Fatalf("изображение превысило остаток бюджета %d", remaining)
		}
	}
}
