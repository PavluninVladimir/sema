package engine

import (
	"errors"
	"fmt"
	"github.com/PavluninVladimir/sema/server/internal/embed"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecisionRouteWithoutTypeSafe(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	if err := e.AddModel(ModelConf{Name: "local", Type: "openai", BaseURL: "http://127.0.0.1:51889/v1", Model: "chat-a"}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeProvider{answer: `{"choice":"spam","confidence":0.97}`}
	e.setProvider("local", fake)
	if err := e.SetDecisionConnection("local"); err != nil {
		t.Fatal(err)
	}
	p := e.JevPolicy()
	if p.Mode != JevOff {
		t.Fatal("enabled by selecting model")
	}
	p.Mode, p.DailyMicros, p.AttemptMicros = JevShadow, 500, 100
	if err := e.SaveJevPolicy(p); err != nil {
		t.Fatal(err)
	}
	m := &store.Message{MessageID: "<test>", Subject: "Добрый день"}
	res, _, sent, err := e.askJevMail(t.Context(), m, p, "test-1")
	if err != nil || !sent || !res.Spam || res.Model != "local" || fake.calls != 1 || !strings.Contains(fake.last, m.Subject) {
		t.Fatal(res, sent, err, fake.calls)
	}
	fake.answer = `{"choice":"unknown","confidence":0.99}`
	if _, _, _, err = e.askJevMail(t.Context(), m, p, "test-2"); err == nil {
		t.Fatal("invalid choice")
	}
	if err = e.SetLearnJev(true); err != nil {
		t.Fatal(err)
	}
	chat, err := st.CreateChat("Тест")
	if err != nil {
		t.Fatal(err)
	}
	fake.answer = `{"choice":"reusable","confidence":1}`
	got := e.reviewLearningWithJev(t.Context(), &store.SkillDraft{Chat: chat, Text: "Сверь итог", Print: "review"})
	if !strings.Contains(got, "local") || fake.calls != 3 {
		t.Fatal(got, fake.calls)
	}
	e.dropProvider("local")
	if _, _, sent, _ = e.askJevMail(t.Context(), m, p, "test-3"); sent {
		t.Fatal("unavailable model")
	}
}
func TestLocalVectorsDefaultFallback(t *testing.T) {
	e, st := newTestEngine(t, "", nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer local-token" {
			t.Error("wrong vector route", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"index":0,"embedding":[1,0]}]}`)
	}))
	defer srv.Close()
	for _, id := range []string{"a", "b", "bge-m3"} {
		if err := e.AddModel(ModelConf{Name: id, Type: "openai", BaseURL: srv.URL + "/v1", Model: id, APIKey: "local-token"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.SelectVector("bge-m3"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetActiveProvider("a"); err != nil {
		t.Fatal(err)
	}
	if err := e.SetDefaultSpare("b"); err != nil {
		t.Fatal(err)
	}
	a, b := &fakeProvider{err: errors.New("offline")}, &fakeProvider{answer: "резерв"}
	e.setProvider("a", a)
	e.setProvider("b", b)
	m := &store.Message{MessageID: "<test>", Subject: "Рабочий план", Status: store.StatusInboxOK}
	if err := st.InsertMessage(m); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEmbedding(m.ID, embed.EncodeVec([]float32{1, 0})); err != nil {
		t.Fatal(err)
	}
	ans, err := e.Ask(t.Context(), "план")
	if err != nil || ans != "резерв" || a.calls != 1 || b.calls != 1 {
		t.Fatal(ans, err, a.calls, b.calls)
	}
	if err := e.SetDefaultSpare(roleNoneName); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Ask(t.Context(), "план"); err == nil || b.calls != 1 {
		t.Fatal("unexpected fallback")
	}
}
