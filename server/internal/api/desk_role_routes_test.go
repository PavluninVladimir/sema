package api

import (
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"strings"
	"testing"
)

func TestDeskRoleRoutes(t *testing.T) {
	s, _ := testServer(t)
	for name, id := range map[string]string{"TextA": "chat-a", "TextB": "chat-b", "Vectors": "mlx-community/bge-m3", "Art": "FLUX.1-schnell"} {
		if err := s.eng.AddModel(engine.ModelConf{Name: name, Type: "openai", BaseURL: "http://127.0.0.1:51889/v1", Model: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.eng.SetActiveProvider("TextA"); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]*Select {
		d := &Document{desk: true, offline: true}
		if err := s.buildModelsSection(d, "", "", "", 10); err != nil {
			t.Fatal(err)
		}
		out := map[string]*Select{}
		for _, c := range d.Components {
			if c.ID == "roles-table" {
				for _, r := range c.Children {
					for _, cell := range r.Cells {
						if sel := cell.Select; sel != nil {
							if sel.OptionsRef != "" {
								sel.Options = d.OptionSets[sel.OptionsRef]
							}
							out[sel.Action.Action] = sel
						}
					}
				}
			}
		}
		return out
	}
	before := s.eng.JevPolicy()
	rows := read()
	for act, name := range map[string]string{"set_default_spare": "TextB", "choose_vector_connection": "Vectors", "choose_image_connection": "Art", "set_decision_model": "jev-1.13.0"} {
		sel := rows[act]
		if sel == nil {
			t.Fatal("missing", act)
		}
		value := ""
		for _, v := range sel.Options {
			if modelName(v) == name {
				value = v
			}
		}
		if value == "" {
			t.Fatal(act, sel.Options)
		}
		if _, err := s.execute(actionRequest{Action: act, desk: true, Params: map[string]string{sel.Name: value}}); err != nil {
			t.Fatal(act, err)
		}
		if got := read()[act]; got == nil || got.Value != value {
			t.Fatal("not retained", act, value, got)
		}
	}
	before.Model = "jev-1.13.0"
	if s.eng.JevPolicy() != before || s.eng.EmbedModel() != "mlx-community/bge-m3" || s.eng.EmbedBaseURL() != "http://127.0.0.1:51889/v1" || s.eng.ImageConnection() != "Art" || s.eng.DefaultSpare() != "TextB" {
		t.Fatal("routing")
	}
	for _, v := range rows["set_decision_model"].Options {
		if modelName(v) == "TextA" {
			if err := s.selectDecisionModel(v); err != nil {
				t.Fatal(err)
			}
			if read()["set_decision_model"].Value != v {
				t.Fatal("selection lost")
			}
		}
	}
	if s.eng.JevPolicy().Connection != "TextA" || s.eng.JevPolicy().Mode != before.Mode {
		t.Fatal("decision model")
	}
	if strings.Contains(strings.Join(rows["set_default_spare"].Options, ","), "Vectors") {
		t.Fatal("vector in chat")
	}
	if s.eng.SetDefaultSpare("TextA") == nil || s.selectDecisionModel("fake") == nil || s.eng.SelectVector("TextB") == nil || s.eng.SelectImageConnection("Vectors") == nil {
		t.Fatal("incompatible model accepted")
	}
}
