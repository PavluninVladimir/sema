package web

import (
	"strings"
	"testing"
)

func TestMailSenderDisclosureRequiresAnExplicitSender(t *testing.T) {
	for _, screen := range []Screen{
		{Addr: "mail-client:received~0~21~", PanelKind: "mail", Blocks: []Block{
			{Kind: "заголовок", Text: "Сверка"},
			{Kind: "строка", Name: "Анна", Caption: "28.12.2026 10:00"},
		}},
		{Addr: "mail-client:letter~fixture", Title: "Сверка"},
	} {
		t.Run(screen.Addr, func(t *testing.T) {
			plain, err := Render(screen)
			if err != nil || strings.Contains(string(plain), "data-sender-toggle") {
				t.Fatal("карточка не должна появляться без выданного отправителя", err)
			}
			screen.Sender = &MailSender{Key: `fixture" key`, Name: `<img src=outside>`, Email: "anna@example.test", Exchange: true}
			markup, err := Render(screen)
			if err != nil {
				t.Fatal(err)
			}
			body := string(markup)
			for _, want := range []string{`data-sender-key="fixture&#34; key"`, `data-sender-exchange`, `aria-controls="mail-sender-card" aria-expanded="false"`,
				`role="region" aria-labelledby="mail-sender-toggle" hidden`, `<img alt="" data-sender-photo hidden>`, `&lt;img src=outside&gt;`, "anna@example.test"} {
				if !strings.Contains(body, want) {
					t.Errorf("в карточке отсутствует %q", want)
				}
			}
			if strings.Count(body, `id="mail-sender-card"`) != 1 || strings.Contains(body, `<img src=outside>`) || strings.Contains(body, `/api/pwa/sender`) {
				t.Error("карточка должна быть единственной, с экранированным текстом и без автоматического запроса")
			}
			screen.Sender = &MailSender{Name: "Анна", Email: "anna@example.test"}
			local, err := Render(screen)
			if err != nil || !strings.Contains(string(local), `data-sender-toggle`) || strings.Contains(string(local), `data-sender-exchange`) {
				t.Fatal("для обычного отправителя нужны имя и адрес без признака Exchange", err)
			}
		})
	}
}
