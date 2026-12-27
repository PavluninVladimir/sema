package mail

import (
	"strings"
	"testing"
)

func TestDeskLetterBannerAndGutters(t *testing.T) {
	raw := `<table width="100%" bgcolor="#f6f6f6"><tr><td align="center">
 <table width="500" bgcolor="#ffffff"><tr><td style="padding:0cm 15pt 0cm 15pt"><img src="cid:hero.png" width=458 height=239></td></tr></table>
 <table width="500" bgcolor="#ffffff"><tr><td style="padding:4% 4% 4% 4%"><p>Уважаемые коллеги!</p></td></tr></table></td></tr></table>`
	parts := []DeskPart{{Type: "image/jpeg", Name: "Hero.png", Inline: true}}
	raw = BindLetterImages(raw, "", parts)
	if parts[0].CID != "hero.png" {
		t.Fatal("missing explicit reference")
	}
	first, stable := DisplayPendingPictures(raw, nil)
	if !stable || !strings.Contains(first, "aspect-ratio:458/239") || strings.Contains(first, "cid:") {
		t.Fatal(first)
	}
	if _, ok := DisplayPendingPictures(strings.ReplaceAll(raw, "height=239", ""), nil); ok {
		t.Fatal("unknown size should not reflow the body")
	}
	pictures := map[string]string{"hero.png": "data:image/jpeg;base64,AAAA"}
	final := DisplayPictures(raw, pictures)
	if !strings.Contains(final, pictures["hero.png"]) {
		t.Fatal(final)
	}
	for _, body := range []string{first, final} {
		for _, want := range []string{"padding:0cm 15pt 0cm 15pt;", "padding:4% 4% 4% 4%;", "Уважаемые коллеги!"} {
			if !strings.Contains(body, want) {
				t.Fatal(body)
			}
		}
	}
	for _, bad := range []string{"100%", "4% -4%", "7cm", "3in", "0 0 url(//server)"} {
		if letterStyle("padding", bad) != "" {
			t.Fatal(bad)
		}
	}
}

func TestDeskImageOnlyBackground(t *testing.T) {
	raw := `<table><tr><td style="background-image:url('cid:photo@local')">&nbsp;</td></tr><tr><td background="https://invalid.example/a">Текст</td></tr></table>`
	if !ReferencedImages(raw)["photo@local"] || len(ExternalPictures(raw)) != 0 {
		t.Fatal("background sources")
	}
	out := DisplayPictures(raw, map[string]string{"photo@local": "data:image/png;base64,AAAA"})
	if strings.Count(out, "<img") != 1 || strings.Contains(out, "https:") || strings.Contains(out, "url(") || !strings.Contains(out, "Текст") {
		t.Fatal(out)
	}
}

func TestDeskNoAmbiguousInlineNames(t *testing.T) {
	part := DeskPart{Type: "image/jpeg", Inline: true, Name: "a.jpg"}
	for _, parts := range [][]DeskPart{{part, part}, {{Type: "image/jpeg", Name: "a.jpg"}}, {part, {CID: "a.jpg"}}} {
		BindLetterImages(`<img src="cid:a.jpg">`, "", parts)
		if parts[0].CID != "" {
			t.Fatal(parts)
		}
	}
}
