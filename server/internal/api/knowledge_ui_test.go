package api

import (
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestKnowledgePickerLabels(t *testing.T) {
	s, st := testServer(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(doc Document, name string, want map[string]string) {
		t.Helper()
		for _, c := range doc.Components {
			for _, f := range c.Fields {
				if f.Name != name {
					continue
				}
				if len(want) == 0 || len(f.Options) != len(want)+1 || len(f.Options) != len(f.OptionLabels) || f.Options[0] != "" || !strings.HasPrefix(f.OptionLabels[0], "Выберите") {
					t.Fatalf("%s: %+v", name, f)
				}
				seen := map[string]bool{}
				for i, id := range f.Options[1:] {
					if want[id] == "" || seen[id] || !strings.HasSuffix(f.OptionLabels[i+1], want[id]) {
						t.Fatalf("%s: %v / %v", name, f.Options, f.OptionLabels)
					}
					seen[id] = true
				}
				return
			}
		}
		if len(want) > 0 {
			t.Fatalf("нет поля %s", name)
		}
	}
	pages, tasks, readers := map[string]string{}, map[string]string{}, map[string]string{}
	for _, id := range []string{"", "A", "B"} {
		if id != "" {
			pages[id] = "Страница " + id
			tasks[id] = "Задача " + id
			must(st.SaveWikiPage(store.WikiPage{ID: id, Title: pages[id]}))
			must(st.SavePersonalTask(store.PersonalTask{ID: id, Title: tasks[id], Priority: 2}))
			name := "wiki" + strings.ToLower(id)
			tool := "wiki_get_page"
			must(st.SaveMCPServer(&store.MCPServer{Name: name, URL: "https://example.invalid", Enabled: true, Tools: []string{tool}}))
			must(st.SetMCPRules(name, map[string]string{tool: engine.PolicyAllow}, engine.PolicyDeny))
			readers[workToken([]string{name, tool})] = name + " · " + tool
		}
		task := Document{Components: make([]Component, 2)}
		must(s.taskExtras(&task, store.PersonalTask{ID: "test", Version: 1}))
		check(task, "page", pages)
		var page, imp Document
		must(s.pageExtras(&page, store.WikiPage{ID: "test"}))
		check(page, "task", tasks)
		check(page, "other", pages)
		must(s.importForm(&imp, ""))
		check(imp, "reader", readers)
	}
	for part, target := range map[string]string{"new:page:A": wikiAddr("A"), "new:parent:B": taskAddr("B")} {
		var doc Document
		must(s.personalPage(&doc, personalScreen+"~"+part))
		if got := doc.Components[0].Actions[0].Target; got != target {
			t.Errorf("%s: %s", part, got)
		}
	}
}
func TestKnowledgeDateFilters(t *testing.T) {
	for _, mode := range []string{"list", "board", "calendar"} {
		for _, p := range []map[string]string{{"month": "2026-13"}, {"day": "2026-02-29"}, {"day": "2026-12-01", "month": "2026-11"}} {
			if _, err := filterTarget(actionRequest{Target: mode, Params: p}); err == nil {
				t.Errorf("%s: %v", mode, p)
			}
		}
		if _, err := filterTarget(actionRequest{Target: mode, Params: map[string]string{"day": "2028-02-29", "month": "2028-02"}}); err != nil {
			t.Fatal(err)
		}
	}
}
