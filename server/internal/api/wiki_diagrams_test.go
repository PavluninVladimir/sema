package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWikiDiagramsScopeAndOffsets(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveProject(store.PersonalProject{ID: "WORK", Name: "Пуск", MeetingColor: "blue", Owner: "Я", Phase: "В работе"}); err != nil {
		t.Fatal(err)
	}
	body := "---\r\ntags: [проект]\r\n---\r\nОтчёт\r\n\r\n  ~~~~Draw.IO option\r\n  секретный исходник\r\n  ~~~~\r\n\r\n> ```quote\n> skip\n> ```\n\n```\n~~~skip\n```\n\n```FutureLang\nследующий\n```\n"
	for _, p := range []store.WikiPage{
		{ID: "A", Title: "Модель", Project: "WORK", Body: body},
		{ID: "B", Title: "Другая", Body: "```mermaid\nскрытая схема\n```"},
		{ID: "C", Title: "Без блоков", Project: "WORK", Body: "Обычный документ"},
	} {
		if err := st.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	get := func(screen, query string) *Document {
		t.Helper()
		doc, err := s.buildScreenForPhone(screen, "", query, 0, false, false, deskLayout)
		if err != nil || doc.Wiki == nil {
			t.Fatal(screen, err)
		}
		return doc
	}
	addr := wikiDiagramsScreen + "@WORK"
	doc := get(addr, "")
	if doc.Screen != addr || doc.ActivePanel != addr || doc.Wiki.Project != "WORK" || doc.Wiki.Current.ID != "" || doc.Storable {
		t.Fatalf("screen=%q panel=%q wiki=%+v", doc.Screen, doc.ActivePanel, doc.Wiki)
	}
	items := doc.Wiki.Diagrams
	if len(items) != 2 {
		t.Fatalf("items=%+v", items)
	}
	for i, want := range []store.WikiDiagram{
		{PageID: "A", Title: "Модель", Version: 1, Project: "WORK", Language: "sema", Offset: strings.Index(body, "  секретный")},
		{PageID: "A", Title: "Модель", Version: 1, Project: "WORK", Language: "futurelang", Offset: strings.Index(body, "следующий")},
	} {
		if items[i] != want {
			t.Fatalf("got %+v want %+v", items[i], want)
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil || strings.Contains(string(raw), "секретный") || strings.Contains(string(raw), "скрытая") || !strings.Contains(string(raw), `"PageID":"A"`) {
		t.Fatalf("unexpected payload: %s (%v)", raw, err)
	}
	if len(get(wikiDiagramsScreen, "").Wiki.Diagrams) != 3 || len(get(wikiDiagramsScreen, " МОдЕль ").Wiki.Diagrams) != 2 || len(get(addr, "СЕКРЕТ").Wiki.Diagrams) != 2 {
		t.Fatal("search")
	}
	for _, query := range []string{"Схема Сёмы", "схема семы"} {
		matched := get(addr, query).Wiki.Diagrams
		if len(matched) != 1 || matched[0].Language != "sema" {
			t.Fatalf("поиск схемы %q: %+v", query, matched)
		}
	}
	empty := get(addr, "скрытая")
	raw, err = json.Marshal(empty.Wiki)
	if err != nil || !strings.Contains(string(raw), `"Diagrams":[]`) {
		t.Fatalf("empty index: %s", raw)
	}
	for _, screen := range []string{wikiScreen, wikiScreen + "@WORK", wikiScreen + ":view:A@WORK"} {
		if get(screen, "").Wiki.Diagrams != nil {
			t.Fatal("unexpected diagram index", screen)
		}
	}
	if _, err := s.buildScreenForPhone(wikiDiagramsScreen+"@missing", "", "", 0, false, false, deskLayout); err == nil {
		t.Fatal("unknown scope")
	}
	web, err := s.buildScreenForPhone(addr, "", "Модель", 0, false, false, wikiPWALive)
	if err != nil || web.Wiki == nil || !slices.Equal(web.Wiki.Diagrams, items) || web.Wiki.Project != "WORK" || web.Screen != addr || web.Storable {
		t.Fatalf("PWA diagrams differ from Desk: %v", err)
	}
	if data := toScreen(web).WikiData; !strings.Contains(data, `"Diagrams":[`) || strings.Contains(data, "секретный") || strings.Contains(data, "скрытая") {
		t.Fatal("invalid web diagram projection")
	}
	snapshot := *web
	snapshot.Storable = true
	if toScreen(&snapshot).WikiData != "" {
		t.Fatal("wiki payload in snapshot")
	}
	web, err = s.buildScreenForPhone(addr, "", "скрытая", 0, false, false, wikiPWALive)
	if err != nil || web.Wiki == nil || len(web.Wiki.Diagrams) != 0 {
		t.Fatalf("PWA search ignored project scope: %v", err)
	}
}

func wikiPWALive(o *screenOptions) { o.pwa = true }

func TestWikiDiagramsOnlyForLiveOwner(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveWikiPage(store.WikiPage{ID: "A", Title: "Модель", Body: "~~~bpmn\n<definitions><process id='P'/></definitions>\n~~~"}); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []string{wikiDiagramsScreen, wikiScreen + ":new", wikiScreen + ":edit:A", wikiScreen + ":view:A"} {
		for _, tc := range []struct {
			name     string
			snapshot bool
			options  []screenOpt
		}{
			{"ordinary", false, nil},
			{"PWA guest", false, []screenOpt{wikiPWALive, func(o *screenOptions) { o.guest = true }}},
			{"PWA prefetch", false, []screenOpt{wikiPWALive, func(o *screenOptions) { o.prefetch = true }}},
			{"PWA snapshot", true, []screenOpt{wikiPWALive}},
			{"Desk guest", false, []screenOpt{deskLayout, func(o *screenOptions) { o.guest = true }}},
			{"Desk prefetch", false, []screenOpt{deskLayout, func(o *screenOptions) { o.prefetch = true }}},
			{"Desk snapshot", true, []screenOpt{deskLayout}},
		} {
			doc, err := s.buildScreenForPhone(screen, "", "", 0, false, tc.snapshot, tc.options...)
			if err == nil || doc != nil && doc.Wiki != nil {
				t.Errorf("%s unexpectedly available for %s", screen, tc.name)
			}
		}
	}
}

func TestWikiProcessesDeskAndPWA(t *testing.T) {
	s, st := testServer(t)
	if err := st.SaveProject(store.PersonalProject{ID: "WORK", Name: "Пуск", MeetingColor: "blue", Owner: "Я", Phase: "В работе"}); err != nil {
		t.Fatal(err)
	}
	const first = `<b:definitions xmlns:b="http://www.omg.org/spec/BPMN/20100524/MODEL"><b:process id="First" name="Раз &amp; два"><b:task id="private_task"/></b:process><b:process id="Second"/></b:definitions>`
	const duplicate = `<definitions><process id="Dup"/></definitions>`
	fence := func(xml string) string { return "~~~BPMN\n" + xml + "\n~~~\n" }
	body := "Схема\n\n" + fence(first) + fence(duplicate) + fence(duplicate) + "~~~json\nprivate_other\n~~~\n"
	for _, p := range []store.WikiPage{
		{ID: "A", Title: "Модель", Body: body},
		{ID: "B", Title: "Без имени", Body: fence(`<definitions><process id="First"/></definitions>`)},
		{ID: "C", Title: "Страница", Project: "WORK", Body: "Открытая страница"},
	} {
		if err := st.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, client := range []screenOpt{deskLayout, wikiPWALive} {
		for _, mode := range []string{"new", "edit:C", "view:C"} {
			doc, err := s.buildScreenForPhone(wikiScreen+":"+mode+"@WORK", "", "", 0, false, false, client)
			if err != nil {
				t.Fatal(err)
			}
			if doc.Storable || doc.Wiki == nil {
				t.Fatal("expected live Wiki only", mode)
			}
			items := doc.Wiki.Processes
			wantXML := first
			if mode == "view:C" {
				wantXML = ""
			}
			if len(items) != 2 || items[0].PageID != "B" || items[0].Name != "" || items[0].ProcessID != "First" || items[1] != (store.WikiProcess{
				PageID: "A", Title: "Модель", Version: 1, Name: "Раз & два", ProcessID: "First", Offset: strings.Index(body, first), XML: wantXML,
			}) {
				t.Fatalf("%s: %+v", mode, items)
			}
			raw, err := json.Marshal(doc.Wiki)
			if doc.pwaLive && toScreen(doc).WikiData != string(raw) {
				t.Fatal("incomplete web process projection", mode)
			}
			if err != nil || strings.Contains(string(raw), "private_task") != (wantXML != "") || strings.Contains(string(raw), "private_other") || !strings.Contains(string(raw), `"Name":""`) {
				t.Fatalf("payload: %s (%v)", raw, err)
			}
		}
	}
	items, err := st.WikiDiagrams("", "Модель")
	encoded, _ := json.Marshal(items)
	if strings.Contains(string(encoded), "private_task") {
		t.Fatal("XML in diagrams")
	}
	if err != nil || len(items) != 4 || items[0].ProcessID != "First" || items[0].Name != "Раз & два" || items[3].ProcessID != "" || items[3].Name != "" {
		t.Fatal(items, err)
	}
	for _, screen := range []string{wikiScreen, wikiDiagramsScreen} {
		doc, err := s.buildScreenForPhone(screen, "", "", 0, false, false, deskLayout)
		if err != nil || doc.Wiki.Processes != nil {
			t.Fatal(screen, err)
		}
	}
}
