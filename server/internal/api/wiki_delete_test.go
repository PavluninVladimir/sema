package api

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestWikiDeletePWA(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.WikiPage{{ID: "legacy-id", Title: "Удаляемая"}, {ID: "child", Title: "Дочерняя", Parent: "legacy-id"}} {
		if err := st.SaveWikiPage(p); err != nil {
			t.Fatal(err)
		}
	}
	const id = "legacy-id"
	view := wikiScreen + ":view:" + id
	for _, route := range []string{wikiScreen, view} {
		for _, agent := range []string{"Mozilla/5.0 (Macintosh)", "Mozilla/5.0 (iPhone) Mobile"} {
			req := asBrowser("GET", "/ui?screen="+url.QueryEscape(route), "", session)
			req.Header.Set("User-Agent", agent)
			resp := serve(s, req)
			body := resp.Body.String()
			if resp.Code != http.StatusOK || !strings.Contains(body, "desk_wiki_delete") ||
				!strings.Contains(body, `data-confirm-ok="Удалить страницу"`) ||
				!strings.Contains(body, `class="action wk-delete" aria-label="Удалить страницу" title="Удалить страницу"`) ||
				!strings.Contains(body, "1~"+id) || !strings.Contains(body, "Дочерние страницы останутся") {
				t.Fatal("нет подтверждаемого удаления", route, agent, resp.Code)
			}
		}
	}

	form := url.Values{"action": {"desk_wiki_delete"}, "screen": {wikiScreen}, "target": {"1~" + id}}
	send := func(mode string) int {
		t.Helper()
		req := asBrowser("POST", "/do", form.Encode(), session)
		switch mode {
		case "cross-site":
			req.Header.Set("Origin", "https://foreign.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		case "no-session":
			req.Header.Del("Cookie")
		case "prefetch":
			req.Header.Set("X-Sema-Prefetch", "1")
		}
		return serve(s, req).Code
	}
	send("unconfirmed")
	form.Set("confirmed", "true")
	for _, mode := range []string{"cross-site", "no-session", "prefetch"} {
		if code := send(mode); code == http.StatusOK {
			t.Fatalf("%s: отклонённый запрос вернул %d", mode, code)
		}
	}
	form.Set("target", "2~"+id)
	send("stale")
	form.Set("target", "1~"+id)
	form.Set("screen", wikiScreen+":view:child")
	send("other-document")
	if _, err := st.WikiPage(id); err != nil {
		t.Fatal("страница удалена без подходящего запроса", err)
	}
	form.Set("screen", view)
	if code := send("confirmed"); code != http.StatusOK {
		t.Fatal(code)
	}
	if _, err := st.WikiPage(id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("страница не удалена", err)
	}
	child, err := st.WikiPage("child")
	if err != nil || child.Parent != "" || child.Version != 2 {
		t.Fatal(child, err)
	}
}
