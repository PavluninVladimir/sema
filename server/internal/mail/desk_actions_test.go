package mail

import (
	"strings"
	"testing"
)

func TestDeskActionGroup(t *testing.T) {
	const pair = `<div><table width="152" align="right"><tr><td><a href="https://example.org/a">Да</a></td></tr></table> <!--[if mso]><![endif]--> <table align="left" width="160"><tr><td>Нет</td></tr></table></div>`
	single := `<table align="right" width="150"><tr><td>Справка</td></tr></table>`
	out := DisplayPictures(pair+single, nil)
	if strings.Count(out, "float:") != 2 || !strings.Contains(out, "float:left;") || !strings.Contains(out, "float:right;") || !strings.Contains(out, "margin-left:auto;") || strings.Contains(out, "https:") {
		t.Fatal(out)
	}
	flex := DisplayPictures(`<style>.row { display:flex; justify-content:space-between; gap:12px; position:fixed; float:url(x) }</style><div class="row"><a style="display:inline-block">Согласен</a><a>Отказаться</a></div>`, nil)
	if !strings.Contains(flex, "display:flex;") || !strings.Contains(flex, "justify-content:space-between;") || !strings.Contains(flex, "gap:12px;") || strings.Contains(flex, "url(") || strings.Contains(flex, "position") {
		t.Fatal(flex)
	}
}

func TestDeskLetterColumnAlignment(t *testing.T) {
	raw := `<table width="100%"><tr><td align="CENTER" bgcolor="#eee"><table width="500"><tr><td align="left">Приглашение</td></tr></table><table width="500"><tr><td>Подпись</td></tr></table></td></tr></table>`
	got := DisplayPictures(raw, nil)
	if !strings.Contains(got, `<td align="center"`) || !strings.Contains(got, `<td align="left"`) || strings.Count(got, "width:min(500px,100%);") != 2 {
		t.Fatal(got)
	}
	if strings.Contains(DisplayPictures(`<div align="center;position:fixed">Пример</div>`, nil), "position") {
		t.Fatal("unvalidated alignment")
	}
}
