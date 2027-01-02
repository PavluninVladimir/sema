package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/web"
)

func TestLibraryProjectMailAndFilters(t *testing.T) {
	s, st := testServer(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreatePersonalProject("p1", "Студия"))
	m := &store.Message{MessageID: "a@b", Account: "проба", Date: time.Now(), Status: store.StatusInboxOK, Direction: "in", Subject: "Студия осенью"}
	must(st.InsertMessage(m))
	f := &store.Attachment{Filename: "договор.pdf", Size: 2048, MessageID: m.ID}
	g := &store.Attachment{Filename: "другая.xlsx", Size: 128, Extracted: "Показатели"}
	must(st.InsertAttachment(f))
	must(st.InsertAttachment(g))
	must(st.IndexProjectDocument("p1", g, g.Extracted))
	render := func(addr string) string {
		t.Helper()
		d, err := s.buildScreenForPhone(addr, "", "", 50, false, false, func(o *screenOptions) { o.pwa = true })
		must(err)
		html, err := web.Render(toScreen(d))
		must(err)
		return string(html)
	}
	check := func(html string, parts ...string) {
		t.Helper()
		for _, key := range parts {
			if !strings.Contains(html, key) {
				t.Errorf("нет %q", key)
			}
		}
	}
	review := mailClientScreen + "project~" + fmt.Sprint(m.ID)
	check(render(mailClientScreen+"unlinked~0"), "Проверить связи", "Студия осенью", "library-suggestion")
	check(render(review), "data-library-all", "library-link", "desk_mail_link", "Отмена", `name="message"`, `name="library"`)
	r := actionRequest{Action: "desk_mail_link", Screen: review, Target: fmt.Sprint(m.ID), owner: true, pwa: true, Params: map[string]string{"project": "p1", "message": "false", "library": "true"}}
	if _, err := s.execute(r); err == nil {
		t.Fatal("пустой выбор")
	}
	r.Params["file."+fmt.Sprint(f.ID)] = "true"
	target, err := s.execute(r)
	must(err)
	if target != hub+"files@p1" {
		t.Fatal(target)
	}
	check(render(target), "library-tabs", "library-heading", "data-library-upload", "library-xlsx", "library-pdf", "library-download", "договор.pdf", "другая.xlsx", "В базе знаний · 1")
	check(render(mailClientScreen+"unlinked~0"), "Проверить связи")
	for mode, only := range map[string]string{"mail": "договор.pdf", "pending": "договор.pdf", "ready": "другая.xlsx"} {
		html := render(hub + "files:" + mode + "@p1")
		check(html, only)
		if strings.Contains(html, "договор.pdf") && strings.Contains(html, "другая.xlsx") {
			t.Fatal("фильтр", mode)
		}
	}
	r.Params["message"] = "true"
	_, err = s.execute(r)
	must(err)
	check(render(hub+"files:mail@p1"), "К письму", "Студия осенью")
}
