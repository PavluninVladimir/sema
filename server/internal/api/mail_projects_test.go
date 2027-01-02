package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskMailProject(t *testing.T) {
	s, st := testServer(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreatePersonalProject("p1", "Студия"))
	m := &store.Message{MessageID: "one@test", Account: "проба", Date: time.Now(), Subject: "Студия обсуждает план", Status: store.StatusInboxOK, Direction: "in"}
	must(st.InsertMessage(m))
	for _, name := range []string{"план.pdf", "фото.jpg"} {
		must(st.InsertAttachment(&store.Attachment{MessageID: m.ID, Filename: name}))
	}
	id := strconv.FormatInt(m.ID, 10)
	open := func(screen string) *Document {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", "", 50, false, false, deskLayout)
		must(err)
		return d
	}
	has := func(d *Document, sub string) bool {
		data, err := json.Marshal(d)
		must(err)
		return strings.Contains(string(data), sub)
	}
	d := open(deskLetterAddress(0, m.ID, m.Account))
	page := mailClientScreen + "project~" + id
	unlinked := mailClientScreen + "unlinked~0"
	if len(d.Panel) != 1 || d.Panel[0].Level != LevelWarn || !d.MailProjects || d.ActivePanel != deskLetterAddress(0, m.ID, m.Account) || !has(open(unlinked), page) {
		t.Fatal("нет подсветки и выбора", d.Panel)
	}
	for _, part := range []string{"project~" + id, "unlinked~0"} {
		if err := s.buildMailClient(&Document{}, part, 50); err == nil {
			t.Fatal("чужой клиент", part)
		}
	}
	formDoc := open(page)
	form := formDoc.Components[len(formDoc.Components)-1]
	if form.Submit == nil || len(form.Fields) != 5 || form.Fields[0].Value != "p1" || form.Fields[1].Value != "true" || form.Fields[2].Value != "true" {
		t.Fatal("выбор проекта и вложений", form.Fields)
	}
	req := actionRequest{Screen: page, Action: form.Submit.Action, Target: form.Submit.Target, Params: map[string]string{"project": "p1", form.Fields[1].Name: "true", form.Fields[2].Name: "false"}}
	for _, access := range [][2]bool{{false, false}, {false, true}, {true, false}} {
		req.desk, req.owner = access[0], access[1]
		if _, err := s.execute(req); err == nil {
			t.Fatal("доступ без прав", access)
		}
	}
	req.desk, req.owner = true, true
	redirect, err := s.execute(req)
	must(err)
	summary := open(redirect)
	if !has(summary, "план.pdf") || has(summary, "фото.jpg") || !has(summary, "msg:"+id) || !has(summary, "desk_mail_unlink") || has(open(unlinked), page) {
		t.Fatal("материалы проекта", redirect, summary.Heading)
	}
	row := open("inbox").Panel[0]
	if row.Level == LevelWarn || !strings.Contains(row.Preview, "Студия") {
		t.Fatal(row)
	}
	_, err = s.execute(actionRequest{Action: "desk_mail_unlink", Target: "mail~" + id, Screen: redirect, desk: true, owner: true})
	must(err)
	summary = open(redirect)
	if !has(summary, "план.pdf") || has(summary, "msg:"+id) || !has(open(unlinked), page) {
		t.Fatal("независимость связей")
	}
}

func TestMailProjectHint(t *testing.T) {
	projects := []store.PersonalProject{{ID: "a", Name: "Альфа"}, {ID: "b", Name: "Бета"}}
	files := []store.MailProjectFile{{Projects: []string{"b"}}}
	if id, _ := mailProjectHint("Отчёт", projects, files); id != "b" {
		t.Fatal(id)
	}
	if id, _ := mailProjectHint("АЛЬФА", projects, files); id != "" {
		t.Fatal("неоднозначная подсказка", id)
	}
}
