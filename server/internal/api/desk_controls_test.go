package api

import (
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"golang.org/x/text/encoding/charmap"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeskTimings(t *testing.T) {
	var s Server
	h := s.timedAPI("/api/ui", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/ui?screen=private-data", nil))
	b := s.deskAPI.summary(time.Time{})
	if len(b.Children) != 1 || b.Children[0].Cells[0].Text != "1" || strings.Contains(fmt.Sprint(b), "private-data") {
		t.Fatal(b)
	}
	var q deskTimings
	now := time.Now()
	for i := 1; i <= 100; i++ {
		q.record(deskTiming{now, "/api/action", time.Duration(i) * time.Millisecond})
	}
	q.record(deskTiming{now.Add(-time.Hour), "/api/action", time.Second})
	row := q.summary(now).Children[0]
	if row.Cells[0].Text != "100" || row.Cells[2].Text != "95 мс" || row.Cells[3].Text != "100 мс" {
		t.Fatal(row)
	}
	for i := 0; i < sampleSize; i++ {
		q.record(deskTiming{now, "/api/ui", time.Millisecond})
	}
	if len(q.summary(now).Children) != 1 {
		t.Fatal("old rows retained")
	}
}
func TestDeskHealthSeparation(t *testing.T) {
	s, _ := testServer(t)
	for _, settings := range []bool{false, true} {
		d := &Document{desk: true}
		if err := s.buildHealth(d, "", 20, false); err != nil {
			t.Fatal(err)
		}
		s.deskHealth(d, settings)
		ids := map[string]bool{}
		var walk func([]Component)
		walk = func(rows []Component) {
			for _, c := range rows {
				ids[c.ID] = true
				if !settings && (c.Type == "form" || c.Type == "" || len(c.Actions) > 0 || c.Lazy != "") {
					t.Fatalf("unexpected %q %q", c.Type, c.ID)
				}
				walk(c.Children)
			}
		}
		walk(d.Components)
		if ids["desk-api"] == settings || ids["health-thresholds"] != settings || ids["update-check"] != settings {
			t.Fatalf("separation %v", ids)
		}
	}
}
func TestDeskAssignmentChoices(t *testing.T) {
	s, _ := testServer(t)
	for _, name := range []string{"example-chat", "Qwen3-ASR-1.7B-bf16", "bge-m3-mlx-fp16"} {
		if err := s.eng.AddModel(engine.ModelConf{Name: name, Type: "openai", Model: name, BaseURL: "http://127.0.0.1:51888/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	d := &Document{desk: true, offline: true}
	if err := s.buildModelsSection(d, "", "", "", 10); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range d.Components {
		if c.ID == "service-roles" || c.ID == "speech-settings" {
			t.Fatal(c.ID)
		}
		if c.ID != "roles-table" {
			continue
		}
		for _, row := range c.Children {
			found[row.Subtitle] = true
			if row.Subtitle == mailClassifierTitle && row.Cells[0].Select == nil {
				t.Fatal("classifier")
			}
			if row.Subtitle == engine.RoleTranscribe && len(row.Children) != 3 {
				t.Fatal("speech options")
			}
		}
	}
	if !found[engine.RoleTranscribe] || !found[engine.RoleEmbed] || !found["Модель по умолчанию"] {
		t.Fatal(found)
	}
	if !strings.Contains(fmt.Sprint(d.OptionSets["модели"]), "API · 127.0.0.1:51888") {
		t.Fatal(d.OptionSets)
	}
	if !strings.Contains(fmt.Sprint(d.OptionSets["слышащие"]), "Qwen3-ASR") || strings.Contains(fmt.Sprint(d.OptionSets["модели"]), "Qwen3-ASR") || strings.Contains(fmt.Sprint(d.OptionSets["модели"]), "bge-m3") {
		t.Fatal(d.OptionSets)
	}
}
func TestDeskClients(t *testing.T) {
	s, _ := testServer(t)
	doc := &Document{desk: true}
	if err := s.buildModels(doc, deskClientsScreen, "", "", 10); err != nil {
		t.Fatal(err)
	}
	if len(doc.Components) != 2 || len(doc.Components[1].Children) != 3 {
		t.Fatalf("%+v", doc.Components)
	}
	if _, err := s.modelsActions(actionRequest{Action: "add_cli_model", Target: "OpenAI"}); err == nil {
		t.Fatal("API provider accepted as executable")
	}
}

func TestDeskLabelsAndMeetingEncoding(t *testing.T) {
	var s Server
	for _, op := range []string{"sender_photo", "sender_contact", "private-data"} {
		h := s.timedAPI("/api/desk/assist", func(w http.ResponseWriter, r *http.Request) { deskOperation(r, op) })
		h(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/desk/assist?private-data", nil))
	}
	b := s.deskAPI.summary(time.Time{})
	if len(b.Children) != 3 || strings.Contains(fmt.Sprint(b), "private-data") {
		t.Fatal(b)
	}
	plain := "Здравствуйте, коллеги! Жду в 12, я на связи."
	broken, _ := charmap.KOI8R.NewDecoder().String(plain)
	if got := repairMeetingText("Привет · " + broken + " https://example.org"); got != "Привет · "+plain+" https://example.org" {
		t.Fatal(got)
	}
	if got := repairMeetingText("Тема · п╥, ящик Фёдор"); got != "Тема · п╥, ящик Фёдор" {
		t.Fatal(got)
	}
}
