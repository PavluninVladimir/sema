package api

import (
	"context"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/engine"
	"github.com/PavluninVladimir/sema/server/internal/mail"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeskAssist(t *testing.T) {
	s, st := testServer(t)
	acc, _, _ := demoExchange(t, time.Now())
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	ctx := context.Background()
	if r := doRequest(s, "POST", "/api/desk/assist", `{"op":"accounts"}`, "127.0.0.1:8000", ""); r.Code == 200 {
		t.Fatal("missing desk credentials accepted")
	}
	token := "sema_d_" + strings.Repeat("x1", 20)
	t.Setenv(auth.DeskTokenEnv, token)
	if _, err := auth.TakeDeskToken(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	r := doRequest(s, "POST", "/api/desk/assist", `{"op":"accounts"}`, "127.0.0.1:8000", token)
	if r.Code != 200 || !strings.Contains(r.Body.String(), acc.Name) || strings.Contains(r.Body.String(), acc.Password) {
		t.Fatalf("desk token: %d %s", r.Code, r.Body.String())
	}
	if a := s.deskAssist(ctx, deskQuestion{Op: "check", Fields: map[string]string{"body": "Документ во вложении"}}); !strings.Contains(a.Text, "файл") || !strings.Contains(a.Status, "модель") {
		t.Fatal(a)
	}
	for _, account := range []string{acc.Name, "other"} {
		if err := st.IndexLiveMail(account, []store.CoreItem{{Ref: "id@example.org", Title: "Спецификация", Body: "Проект " + account}}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	a := s.deskAssist(ctx, deskQuestion{Op: "search", Account: acc.Name, Query: "Спецификация"})
	if len(a.Sources) != 1 || !strings.Contains(a.Status, "По словам") || strings.Contains(a.Sources[0].Detail, "other") {
		t.Fatal(a)
	}
	var ids []string
	for i, ref := range []string{"", "<msg0@example.org>", ""} {
		m := &store.Message{MessageID: fmt.Sprintf("msg%d@example.org", i), Account: acc.Name, FromAddr: "sender@example.org", Subject: "Одинаковая тема", Snippet: fmt.Sprintf("Содержимое%d", i), Date: time.Now(), Status: store.StatusInboxOK, Direction: "in", Refs: ref}
		if err := st.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, deskLetterAddress(0, m.ID, acc.Name))
	}
	sources, data, ok := s.assistThread(deskQuestion{Screen: ids[1], Thread: ids}, s.eng.DeskMailConfigs())
	if !ok || len(sources) != 2 || strings.Contains(data, "Содержимое2") || !strings.Contains(data, "Содержимое0") {
		t.Fatal(sources, data)
	}
	f := map[string]string{"zone": "Europe/Samara", "start_date": "2026-12-24", "end_date": "2026-12-24", "start_time": "09:30", "end_time": "10:30"}
	start, end, err := deskInterval(f)
	if err != nil || start.UTC().Hour() != 5 || end.Sub(start) != time.Hour {
		t.Fatal(start, end, err)
	}
	f["all_day"] = "true"
	start, end, err = deskInterval(f)
	if err != nil || end.Sub(start) != 24*time.Hour {
		t.Fatal(err)
	}
	f["zone"] = "invalid"
	if _, _, err := deskInterval(f); err == nil {
		t.Fatal("bad zone")
	}
}
func TestDeskAssistModel(t *testing.T) {
	s, _ := testServer(t)
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls++
		if strings.Contains(string(raw), "\"tools\"") || !strings.Contains(string(raw), "Обсуждение") {
			t.Error("wrong context or tools")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"План [1]"}}]}`)
	}))
	defer srv.Close()
	if err := s.eng.AddModel(engine.ModelConf{Type: "openai", BaseURL: srv.URL + "/v1", Name: "fixture", Model: "fixture", Trusted: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetRoleField(engine.RoleChat, "model", "fixture"); err != nil {
		t.Fatal(err)
	}
	q := deskQuestion{Op: "plan", Day: "2026-12-24", Events: []deskCitation{{Title: "Обсуждение", Detail: "09:30", Target: "calendar:event~1"}}}
	a := s.deskAssist(context.Background(), q)
	if a.Text != "План [1]" || len(a.Sources) != 1 || calls != 1 {
		t.Fatal(a, calls)
	}
	if err := s.eng.SetModelTrust("fixture", false); err != nil {
		t.Fatal(err)
	}
	if a := s.deskAssist(context.Background(), q); a.Text != "" || calls != 1 {
		t.Fatal("untrusted request", a, calls)
	}
}
func TestDeskRenderCache(t *testing.T) {
	var c letterRenderCache
	html := `<table align="center" width="640"><tr><td width="400"><a href="https://example.org/"><img src="cid:test"></a></td><td>Название</td></tr></table>`
	first := c.body("a", "", html, "", "", nil)
	if strings.Contains(first.Text, "width:400px") || strings.Contains(first.Text, "text-align:center") || !strings.Contains(first.Text, "width:min(640px,100%)") {
		t.Fatal(first.Text)
	}
	p := map[string]string{"test": "data:image/png;base64,AAAA"}
	if second := c.body("a", "", html, "", "", p); !strings.Contains(second.Text, "<img") {
		t.Fatal(second.Text)
	}
	if x := c.body("b", "", html, "", "", nil); x.Text != first.Text {
		t.Error("image consent crossed messages")
	}
	if x := c.body("a", "", html, "", "", nil); x.Text != first.Text {
		t.Fatal("stale")
	}
	if s := mail.DisplayPictures(`<div dir="rtl" style="border:1px solid #ccc;line-height:1.5">שלום</div>`, nil); !strings.Contains(s, "dir=\"rtl\"") || !strings.Contains(s, "border:1px solid #ccc") {
		t.Fatal(s)
	}
}
func BenchmarkDeskNewsletter(b *testing.B) {
	html := strings.Repeat(`<table role="presentation" width="640"><tr><td width="60"><img src="cid:picture"></td><td style="font-size:14pt;color:#444;padding:5px">Обсуждение итогов недели и планов на следующий месяц</td></tr></table>`, 320)
	for _, hit := range []bool{false, true} {
		b.Run(fmt.Sprintf("cached=%t", hit), func(b *testing.B) {
			var c letterRenderCache
			b.ReportAllocs()
			for b.Loop() {
				if !hit {
					c.items = nil
				}
				if c.body("a", "", html, "", "", nil).Text == "" {
					b.Fatal("no HTML")
				}
			}
		})
	}
}
