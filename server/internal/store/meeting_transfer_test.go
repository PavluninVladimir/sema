package store

import (
	"errors"
	"testing"
)

func TestTransferMeetingWikiTree(t *testing.T) {
	st := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.CreatePersonalProject("WORK", "Релиз"))
	check(st.SavePersonalTask(PersonalTask{ID: "TASK", Title: "Проверить"}))
	key := MeetingKey{Source: "local", Event: "DEMO"}
	check(st.BindMeeting(key, "", "Демо", 0, []string{"TASK"}))
	// Связана только глубокая страница. В переносе должны появиться предки и соседняя ветвь.
	check(st.SaveWikiPage(WikiPage{ID: "ROOT", Title: "План"}))
	check(st.SaveWikiPage(WikiPage{ID: "SECTION", Title: "Раздел", Parent: "ROOT"}))
	check(st.SaveWikiLinked(WikiPage{ID: "LEAF", Title: "Инструкции", Parent: "SECTION", Body: "Оригинал"}, "TASK"))
	check(st.SaveWikiPage(WikiPage{ID: "SIBLING", Title: "Приложение", Parent: "ROOT"}))
	check(st.SaveWikiPage(WikiPage{ID: "OTHER", Title: "Остальное"}))
	check(st.WikiLink("LEAF", "SIBLING", true))
	get := func(id string) WikiPage { t.Helper(); p, err := st.WikiPage(id); check(err); return p }
	show := func() []MeetingObject { t.Helper(); rows, err := st.MeetingObjects(key); check(err); return rows }
	rows := show()
	if len(rows) != 5 || rows[1].ID != "ROOT" || rows[3].ID != "LEAF" || rows[3].Depth != 2 || rows[3].Root != "ROOT" {
		t.Fatal(rows)
	}
	selected := map[string]bool{}
	for _, o := range rows {
		selected[o.Key()] = true
	}
	move := func() error { return st.TransferMeetingProject(key, "Демо", "WORK", 1, rows, selected) }
	selected["page_SIBLING"] = false
	if err := move(); err == nil {
		t.Fatal("разделено дерево")
	}
	selected["page_SIBLING"] = true
	leaf := get("LEAF")
	leaf.Body = "Свежая правка"
	check(st.SaveWikiPage(leaf))
	if err := move(); !errors.Is(err, ErrCalendarRevision) {
		t.Fatal("конфликт версии", err)
	}
	rows = show()
	check(st.SaveWikiPage(WikiPage{ID: "NEW", Title: "Новая", Parent: "SECTION"}))
	if err := move(); !errors.Is(err, ErrCalendarRevision) {
		t.Fatal("конфликт состава", err)
	}
	rows = show()
	for _, o := range rows {
		if o.Project != "" {
			t.Fatal("неполный откат", o)
		}
		selected[o.Key()] = true
	}
	check(move())
	for _, o := range rows {
		if o.Kind == "page" {
			p := get(o.ID)
			if p.Project != "WORK" || p.Parent != o.Parent || p.Version != o.Version+1 {
				t.Fatal(p)
			}
		}
	}
	if get("OTHER").Project != "" || get("LEAF").Body != "Свежая правка" {
		t.Fatal("потеря данных или перенос лишней страницы")
	}
	links, err := st.WorkLinks()
	check(err)
	neighbors, err := st.WikiNeighbors("LEAF")
	check(err)
	// История имеет границы проекта. Исходные версии остаются на месте,
	// новый проект получает только снимок после переноса.
	var originals int
	check(st.db.QueryRow("SELECT COUNT(*) FROM wiki_history WHERE page='LEAF' AND project='' AND version IN (1,2)").Scan(&originals))
	history, err := st.WorkHistory("LEAF", true)
	check(err)
	if len(links) != 1 || len(neighbors) != 1 || originals != 2 || len(history) != 1 || history[0].Version != 3 {
		t.Fatal(links, neighbors, originals, history)
	}
	root := get("ROOT")
	root.Project = ""
	if err := st.SaveWikiPage(root); err == nil {
		t.Fatal("разрешён одиночный перенос корня вне транзакции")
	}
}

func TestMeetingTransferFromLinkedChild(t *testing.T) {
	st := testStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(st.CreatePersonalProject("WORK", "Релиз"))
	for _, task := range []PersonalTask{{ID: "ROOT", Title: "Корень"}, {ID: "A", Parent: "ROOT", Title: "Встреча"}, {ID: "B", Parent: "ROOT", Title: "Подготовка"}, {ID: "OTHER", Title: "Другая группа"}} {
		check(st.SavePersonalTask(task))
	}
	check(st.SaveWikiLinked(WikiPage{ID: "PLAN", Title: "План", Body: "Оригинал"}, "B"))
	k := MeetingKey{Source: "local", Event: "TEST"}
	check(st.BindMeeting(k, "", "Встреча", 0, []string{"A"}))
	shown, err := st.MeetingObjects(k)
	check(err)
	if len(shown) != 4 || shown[0].ID != "ROOT" || shown[1].ID != "A" || shown[2].ID != "B" || shown[3].ID != "PLAN" {
		t.Fatal(shown)
	}
	selected := map[string]bool{"task_ROOT": true, "task_A": true, "task_B": true}
	check(st.TransferMeetingProject(k, "Встреча", "WORK", 1, shown, selected))
	for _, id := range []string{"ROOT", "A", "B", "OTHER"} {
		task, err := st.PersonalTask(id)
		check(err)
		if (task.Project == "WORK") != (id != "OTHER") {
			t.Fatal(task)
		}
	}
	page, err := st.WikiPage("PLAN")
	check(err)
	bindings, err := st.MeetingBindings()
	check(err)
	if page.Project != "" || page.Body != "Оригинал" || len(bindings[k].Tasks) != 1 || bindings[k].Tasks[0].ID != "A" {
		t.Fatal(page, bindings)
	}
}
