package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskProjectFieldsAndColor(t *testing.T) {
	s, st := testServer(t)
	const id = "WORK"
	params := map[string]string{
		"name": "Проект", "owner": "Я", "phase": "В работе", "meeting_color": "blue",
		"custom_fields": `[{"name":" Номер договора ","value":" 42 "},{"name":"Согласовано","value":""}]`,
	}
	save := func(version int64) error {
		_, err := s.personalActions(actionRequest{Action: "personal_project", Target: fmt.Sprintf("%s~%d", id, version), Params: params, desk: true})
		return err
	}
	project := func() store.PersonalProject {
		t.Helper()
		projects, err := st.PersonalProjects()
		if err != nil || len(projects) != 1 {
			t.Fatalf("projects: %+v, %v", projects, err)
		}
		return projects[0]
	}
	if err := save(0); err != nil {
		t.Fatal(err)
	}
	p := project()
	const wantFields = `[{"name":"Номер договора","value":"42"},{"name":"Согласовано","value":""}]`
	if p.CustomFields != wantFields || p.MeetingColor != "blue" {
		t.Fatalf("saved project: %+v", p)
	}
	doc := &Document{deskLive: true}
	if err := projectForm(doc, []store.PersonalProject{p}, id); err != nil {
		t.Fatal(err)
	}
	fields := doc.Components[1].Fields
	fieldsEditor := fields[len(fields)-1]
	if fieldsEditor.Type != "project_fields" || fieldsEditor.Name != "custom_fields" || fieldsEditor.Value != wantFields {
		t.Fatalf("desktop editor: %+v", fieldsEditor)
	}
	web := &Document{}
	if err := projectForm(web, []store.PersonalProject{p}, id); err != nil {
		t.Fatal(err)
	}
	for _, field := range web.Components[1].Fields {
		if field.Name == "custom_fields" {
			t.Fatal("desktop-only field leaked into the web form")
		}
	}

	doc = &Document{deskLive: true}
	if err := s.knowledgePage(doc, "summary", id, []store.PersonalProject{p}); err != nil {
		t.Fatal(err)
	}
	if len(doc.ToolbarActions) == 0 || doc.ToolbarActions[0].Label != "Изменить проект" {
		t.Fatalf("edit action missing from toolbar: %+v", doc.ToolbarActions)
	}
	if doc.Tabs[len(doc.Tabs)-1].Title != "Настройки проекта" {
		t.Fatalf("tabs: %+v", doc.Tabs)
	}
	var showsColor, showsFields bool
	for _, c := range doc.Components {
		showsColor = showsColor || c.Subtitle == "Цвет проекта" && c.Caption == "Синий" && c.Tint == "blue"
		showsFields = showsFields || c.Title == "Дополнительные поля" && len(c.Children) == 2 &&
			c.Children[0].Subtitle == "Номер договора" && c.Children[0].Detail == "42"
		for _, action := range c.Actions {
			if action.Label == "Изменить проект" {
				t.Fatal("duplicate edit action in overview body")
			}
		}
	}
	if !showsColor || !showsFields {
		t.Fatalf("overview omitted color or fields: %+v", doc.Components)
	}

	// Older clients can change the color without overwriting fields.
	delete(params, "custom_fields")
	params["meeting_color"] = "pink"
	if err := save(p.Version); err != nil {
		t.Fatal(err)
	}
	p = project()
	if p.CustomFields != wantFields || p.MeetingColor != "pink" {
		t.Fatalf("color edit: %+v", p)
	}
	delete(params, "meeting_color")
	params["custom_fields"] = "[]"
	if err := save(p.Version); err != nil {
		t.Fatal(err)
	}
	p = project()
	if p.CustomFields != "[]" || p.MeetingColor != "pink" {
		t.Fatalf("clear: %+v", p)
	}
}

func TestProjectFieldsValidation(t *testing.T) {
	if value, err := normalizeProjectFields(""); err != nil || value != "" {
		t.Fatalf("omitted field: %q, %v", value, err)
	}
	if _, err := normalizeProjectFields(fmt.Sprintf(`[{"name":%q,"value":%q}]`, strings.Repeat("ж", 80), strings.Repeat("ё", 1000))); err != nil {
		t.Fatal(err)
	}
	tooMany := "["
	for i := range 31 {
		if i != 0 {
			tooMany += ","
		}
		tooMany += fmt.Sprintf(`{"name":"Поле %d","value":""}`, i)
	}
	tooMany += "]"
	for _, value := range []string{
		`null`, `{}`, `[] []`, `[{"name":" ","value":""}]`, `[{"name":"Код"}]`, `[{"name":"Код","value":null}]`,
		`[{"name":"Код","value":"1"},{"name":" код ","value":"2"}]`,
		fmt.Sprintf(`[{"name":%q,"value":""}]`, strings.Repeat("ж", 81)),
		fmt.Sprintf(`[{"name":"Значение","value":%q}]`, strings.Repeat("ё", 1001)),
		tooMany,
	} {
		if _, err := normalizeProjectFields(value); err == nil {
			t.Errorf("accepted invalid fields: %.100q", value)
		}
	}
}
