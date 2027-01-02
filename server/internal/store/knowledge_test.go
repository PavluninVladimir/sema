package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.db")
	s, e := Open(path)
	fedCheck(t, e)
	defer func() { s.Close() }()
	check := func(e error) { t.Helper(); fedCheck(t, e) }
	p := PersonalProject{ID: "P", Name: "Сириус 2.0", Code: "SIR", Owner: "Я", Phase: "В работе"}
	check(s.SaveProject(p))
	p.ID = "other"
	p.Name = "Дубль"
	if s.SaveProject(p) == nil {
		t.Fatal("дубль кода")
	}
	w := WikiPage{ID: "W", Project: "P", Title: "Комплект документов", Body: "- [ ] Подписать\n- [x] Закрыто\n\n~~~go\n- [ ] Пример\n~~~"}
	check(s.SaveWikiPage(w))
	a := PersonalTask{ID: "A", Title: "Собрать документы", Project: "P", Checks: []CheckItem{{"Паспорт", true}, {"Копии", false}, {"Фото", false}}}
	check(s.SaveTaskLinked(a, w.ID))
	a, e = s.PersonalTask("A")
	check(e)
	num := a.Number
	if s.ConvertCheck(a.ID, a.Version, 1, "Я", "bad") == nil {
		t.Fatal("неверная дата")
	}
	check(s.ConvertCheck(a.ID, a.Version, 1, "Я", "2027-01-03"))
	a, e = s.PersonalTask("A")
	check(e)
	list, e := s.PersonalTasks(false)
	check(e)
	if len(a.Checks) != 2 || !a.Checks[0].Done || a.Checks[1].Done || len(list) != 2 || list[0].Parent != "A" || list[0].Done {
		t.Fatal(a, list)
	}
	child := list[0]
	a.Done = true
	if s.SavePersonalTask(a) == nil {
		t.Fatal("открытый пункт")
	}
	a.Checks[1].Done = true
	if s.SavePersonalTask(a) == nil || s.DeletePersonalTask(a.ID, a.Version) == nil {
		t.Fatal("открытая подзадача")
	}
	child.Done = true
	check(s.SavePersonalTask(child))
	a.Title = "Архив"
	check(s.SavePersonalTask(a))
	child.Version++
	child.Done = false
	if s.SavePersonalTask(child) == nil {
		t.Fatal("родитель выполнен")
	}
	w.Version = 1
	w.Title = "Список"
	check(s.SaveWikiPage(w))
	s.Close()
	s, e = Open(path)
	check(e)
	links, e := s.WorkLinks()
	check(e)
	a, e = s.PersonalTask(links[0].Task)
	check(e)
	w, e = s.WikiPage(links[0].Page)
	check(e)
	if a.Number != num || a.Title != "Архив" || !a.Done || w.Title != "Список" {
		t.Fatal(a, w)
	}
	drafts, e := s.Drafts("W", 2)
	check(e)
	if len(drafts) != 1 || drafts[0].Title != "Подписать" {
		t.Fatal(drafts)
	}
	check(s.ApplyDrafts("W", 2, drafts))
	list, e = s.PersonalTasks(false)
	check(e)
	list[0].Title = "Новое"
	check(s.SavePersonalTask(list[0]))
	check(s.ApplyDrafts("W", 2, drafts))
	list, e = s.PersonalTasks(false)
	check(e)
	if len(list) != 1 {
		t.Fatal(list)
	}
	check(s.RestoreWiki("W", 2, 1))
	if s.ApplyDrafts("W", 2, drafts) == nil {
		t.Fatal("устаревшая редакция")
	}
	history, e := s.WorkHistory("W", true)
	check(e)
	if len(history) != 3 {
		t.Fatal(history)
	}
	check(s.SaveWikiPage(WikiPage{ID: "B", Title: "Дочерняя", Project: "P", Parent: "W"}))
	w.Version = 3
	w.Parent = "B"
	if s.SaveWikiPage(w) == nil {
		t.Fatal("цикл")
	}
}
func TestKnowledgeFederation(t *testing.T) {
	a, b, g := linked(t)
	ctx := context.Background()
	source, peer := node(t, a).ID, node(t, b).ID
	check := func(e error) { t.Helper(); fedCheck(t, e) }
	check(a.s.SavePersonalTask(PersonalTask{ID: "T", Title: "Платёж", Details: "PRIVATE", Assignee: "PRIVATE", Due: "2027-01-01"}))
	w := WikiPage{ID: "W", Title: "План", Body: "Пункт PRIVATE"}
	check(a.s.SaveWikiPage(w))
	check(a.s.SaveWikiPage(WikiPage{ID: "OTHER", Title: "Соседняя", Body: "PRIVATE"}))
	offer := WorkOffer{Group: g, Peers: []string{peer}, Until: time.Now().Unix() + 600, Materials: []WorkMaterial{{Kind: "date", ID: "T"}}}
	issue := func(o WorkOffer) string {
		t.Helper()
		_, d, e := a.s.PreviewWork(o)
		check(e)
		if o.All && a.s.ConfirmWork(o, d, false) == nil {
			t.Fatal("нет подтверждения")
		}
		check(a.s.ConfirmWork(o, d, true))
		check(a.s.ConfirmWork(o, d, true))
		list, e := a.s.WorkGrants()
		check(e)
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Member.Peer == peer {
				return list[i].ID
			}
		}
		t.Fatal("нет разрешения получателя")
		return ""
	}
	read := func(n int) string {
		t.Helper()
		items, e := b.SharedWork(ctx, source)
		check(e)
		if len(items) != n {
			t.Fatal(items)
		}
		raw, _ := json.Marshal(items)
		return string(raw)
	}
	id := issue(offer)
	offer.All = true
	offer.Peers = nil
	other := issue(offer)
	if raw := read(1); raw != `[{"Kind":"date","Title":"Платёж","Due":"2027-01-01"}]` {
		t.Fatal(raw)
	}
	if _, e := b.s.PersonalTask("T"); e == nil {
		t.Fatal("чужая задача")
	}
	if _, e := b.s.WikiPage("W"); e == nil {
		t.Fatal("чужая страница")
	}
	c := testFed(t)
	fedNet(t, a, b, c)
	joinFed(t, a, c, g)
	items, e := c.SharedWork(ctx, source)
	check(e)
	if len(items) != 0 {
		t.Fatal(items)
	}
	remains, e := a.s.RevokeWork(id)
	check(e)
	if !remains {
		t.Fatal("второе основание")
	}
	read(1)
	remains, e = a.s.RevokeWork(other)
	check(e)
	if remains {
		t.Fatal("остаток")
	}
	read(0)
	offer.Materials = []WorkMaterial{{Kind: "fragment", ID: "W", End: 5}}
	fragment := issue(offer)
	if raw := read(1); strings.Contains(raw, "PRIVATE") || strings.Contains(raw, "План") {
		t.Fatal(raw)
	}
	_, e = a.s.RevokeWork(fragment)
	check(e)
	offer.Materials = []WorkMaterial{{Kind: "page", ID: "W"}}
	issue(offer)
	if raw := read(1); strings.Contains(raw, "Соседняя") {
		t.Fatal(raw)
	}
	_, digest, e := a.s.PreviewWork(offer)
	check(e)
	w.Version = 1
	w.Body = "Обновление"
	check(a.s.SaveWikiPage(w))
	read(0)
	if a.s.ConfirmWork(offer, digest, true) == nil {
		t.Fatal("старый просмотр")
	}
	issue(offer)
	check(a.SetMember(g, peer, "paused"))
	check(a.SetMember(g, peer, "member"))
	read(0)
	issue(offer)
	read(1)
	_, e = a.s.db.Exec("UPDATE work_grants SET until_at=unixepoch()-1")
	check(e)
	read(0)
	events, e := a.s.WorkAudit()
	check(e)
	types := map[string]bool{}
	for _, event := range events {
		types[event.Event] = true
	}
	for _, kind := range []string{"grant", "read", "denied", "expired", "revoke"} {
		if !types[kind] {
			t.Fatal("нет события", kind)
		}
	}
	b.Relay = nil
	if v, e := b.SharedWork(ctx, source); e == nil || len(v) > 0 {
		t.Fatal("кэш")
	}
}

func TestKnowledgeReminderAndConflict(t *testing.T) {
	s := testStore(t)
	a := PersonalTask{ID: "test", Title: "Не публиковать", Due: "2099-01-03", Reminder: "За день", Zone: "Asia/Tokyo"}
	fedCheck(t, s.SavePersonalTask(a))
	n, ok := s.OpenNotificationByKey("personal:test")
	if !ok || n.RemindAt != "2099-01-02T00:00:00Z" || strings.Contains(n.Title, a.Title) {
		t.Fatal(n)
	}
	a.Version = 1
	a.Done = true
	fedCheck(t, s.SavePersonalTask(a))
	if _, ok = s.OpenNotificationByKey("personal:test"); ok {
		t.Fatal("напоминание после завершения")
	}
	a.Title = "старая правка"
	if s.SavePersonalTask(a) == nil {
		t.Fatal("конфликт")
	}
	other := testStore(t)
	if _, e := other.PersonalTask(a.ID); e == nil {
		t.Fatal("смешаны профили")
	}
}

func TestKnowledgeUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, e := sql.Open("sqlite", path)
	fedCheck(t, e)
	_, e = db.Exec(`CREATE TABLE personal_projects(id TEXT PRIMARY KEY NOT NULL,name TEXT NOT NULL UNIQUE);
 INSERT INTO personal_projects VALUES('SIR','Сириус 2.0');
 CREATE TABLE wiki_pages(id TEXT PRIMARY KEY NOT NULL,project TEXT NOT NULL DEFAULT '',title TEXT NOT NULL,body TEXT NOT NULL,version INTEGER NOT NULL DEFAULT 1,updated INTEGER NOT NULL);
 INSERT INTO wiki_pages VALUES('W','SIR','Решение','Исходный текст',8,100);
 CREATE TABLE personal_tasks(id TEXT PRIMARY KEY NOT NULL,title TEXT NOT NULL,due TEXT NOT NULL DEFAULT '',done INTEGER NOT NULL DEFAULT 0,version INTEGER NOT NULL DEFAULT 1,project TEXT NOT NULL DEFAULT '',started INTEGER NOT NULL DEFAULT 0);
 INSERT INTO personal_tasks VALUES('T','Собрать документы','2027-01-03',0,3,'SIR',1);`)
	fedCheck(t, e)
	fedCheck(t, db.Close())
	for range 2 {
		s, e := Open(path)
		fedCheck(t, e)
		projects, e := s.PersonalProjects()
		fedCheck(t, e)
		if len(projects) != 1 || projects[0].ID != "SIR" || projects[0].CustomFields != "[]" {
			t.Fatalf("projects after migration: %+v", projects)
		}
		task, e := s.PersonalTask("T")
		fedCheck(t, e)
		page, e := s.WikiPage("W")
		fedCheck(t, e)
		history, e := s.WorkHistory("W", true)
		fedCheck(t, e)
		if task.Version != 3 || task.Number != 1 || task.Project != "SIR" || task.Priority != 2 || !task.Started || page.Version != 8 || page.Body != "Исходный текст" || len(history) != 1 {
			t.Fatal(task, page, history)
		}
		grants, e := s.WorkGrants()
		fedCheck(t, e)
		if len(grants) > 0 {
			t.Fatal("автоматическая публикация")
		}
		fedCheck(t, s.Close())
	}
}

func TestKnowledgeParallelEdits(t *testing.T) {
	s := testStore(t)
	fedCheck(t, s.SavePersonalTask(PersonalTask{ID: "T", Title: "Черновик"}))
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, title := range []string{"Изменение 1", "Изменение 2"} {
		go func() { <-start; results <- s.SavePersonalTask(PersonalTask{ID: "T", Title: title, Version: 1}) }()
	}
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("ожидалась ровно одна правка, получено %v, %v", a, b)
	}
	task, e := s.PersonalTask("T")
	fedCheck(t, e)
	if task.Version != 2 {
		t.Fatal(task)
	}
}

func TestProjectCustomFields(t *testing.T) {
	s := testStore(t)
	fields := `[{"name":"Клиент","value":"Восток"}]`
	p := PersonalProject{ID: "CUSTOM", Name: "Проект", Owner: "Я", Phase: "В работе", CustomFields: fields}
	fedCheck(t, s.SaveProject(p))
	fedCheck(t, s.SaveProject(p)) // retry the create form
	projects, e := s.PersonalProjects()
	fedCheck(t, e)
	if len(projects) != 1 || projects[0].CustomFields != fields {
		t.Fatalf("created: %+v", projects)
	}
	first := projects[0]
	p = first
	p.Name, p.CustomFields = "Новое название", ""
	fedCheck(t, s.SaveProject(p))
	first.Name, first.CustomFields = "Устаревшая форма", "[]"
	if e := s.SaveProject(first); e == nil {
		t.Fatal("stale update succeeded")
	}
	projects, e = s.PersonalProjects()
	fedCheck(t, e)
	if len(projects) != 1 || projects[0].CustomFields != fields || projects[0].Name != p.Name {
		t.Fatalf("unrelated and stale edits: %+v", projects)
	}
	p = projects[0]
	p.CustomFields = "[]"
	fedCheck(t, s.SaveProject(p))
	projects, e = s.PersonalProjects()
	fedCheck(t, e)
	if len(projects) != 1 || projects[0].CustomFields != "[]" {
		t.Fatalf("cleared: %+v", projects)
	}
}
