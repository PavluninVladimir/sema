package web

import (
	"regexp"
	"strings"
	"testing"
)

// Масштаб на телефоне разрешён (ux-audit-fixes 4.2; 4 октября 2026 он был
// запрещён по просьбе владельца, 5 декабря 2026 — решение обратное: щипок
// нужен тому, кто плохо видит). Чтобы iOS не приближал страницу сам у
// поля ввода, поля на телефоне не мельче 16px; двойное касание гасит
// touch-action, щипок больше не гасится ничем.
func TestPhoneZoomAllowed(t *testing.T) {
	read := func(name string) string {
		data, err := files.ReadFile("static/" + name)
		if err != nil {
			t.Fatalf("не прочитан %s: %v", name, err)
		}
		return string(data)
	}
	page := read("index.html")
	for _, ban := range []string{"maximum-scale", "user-scalable=no"} {
		if strings.Contains(page, ban) {
			t.Errorf("в viewport снова %s: зум запрещён", ban)
		}
	}
	css := read("style.css")
	if !strings.Contains(css, "touch-action: manipulation") {
		t.Error("нет touch-action: manipulation: двойное касание снова приближает")
	}
	if !regexp.MustCompile(`input, textarea, select \{ font-size: 16px; \}`).MatchString(css) {
		t.Error("поля ввода на телефоне мельче 16px — iOS будет приближать страницу при фокусе")
	}
	if strings.Contains(read("app.js"), "'gesturestart'") {
		t.Error("щипок снова гасится в app.js")
	}
}

// Размер шрифта в style.css — только ступени шкалы (ux-audit-fixes 4.1):
// 19 разных размеров сводились в шесть. Исключения — 16 у полей ввода, 32
// у показателя, 0 у скрытого текста.
func TestFontSizesOnScale(t *testing.T) {
	data, _ := files.ReadFile("static/style.css")
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), "")
	sizes := regexp.MustCompile(`font-size:\s*([^;}]+)|\bfont:\s*(?:\d{3}\s+)?([^\s;}/]+)`)
	for _, m := range sizes.FindAllStringSubmatch(css, -1) {
		v := strings.TrimSpace(m[1] + m[2])
		switch {
		case strings.HasPrefix(v, "var(--fs-"), v == "inherit", v == "0", v == "16px", v == "16px !important", v == "32px":
		default:
			t.Errorf("размер шрифта вне шкалы: %q — только var(--fs-…)", strings.TrimSpace(m[0]))
		}
	}
	for _, step := range []string{"--fs-meta: 12px", "--fs-row: 13px", "--fs-body: 15px", "--fs-lead: 17px", "--fs-title: 20px", "--fs-display: 28px"} {
		if !strings.Contains(css, step) {
			t.Errorf("в шкале нет ступени %s", step)
		}
	}
}
