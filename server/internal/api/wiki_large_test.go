package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	randv2 "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func largeWikiScreenshot(t *testing.T) (string, string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 540, 440))
	rng := randv2.New(randv2.NewPCG(1, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b := rng.Uint32(), rng.Uint32(), rng.Uint32()
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(r), byte(g), byte(b), 255
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	if raw.Len() < 500<<10 {
		t.Fatalf("too small: %d bytes", raw.Len())
	}
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw.Bytes())
	return "# Снимок\n\n![Снимок](" + url + ")\n\nКонец страницы.", url
}

func TestPWALargeWikiScreenshotSaveReadAndRestore(t *testing.T) {
	s, st := testServer(t)
	session, err := s.auth.OpenSession(1, "браузер", "203.0.113.5", "тест")
	if err != nil {
		t.Fatal(err)
	}
	body, imgURL := largeWikiScreenshot(t)
	id := rand.Text()
	form := url.Values{
		"action": {"desk_wiki_save"}, "target": {id + "~0"}, "screen": {wikiScreen + ":new"},
		"title": {"Снимок"}, "body": {body},
	}
	req := asBrowser("POST", "/do", form.Encode(), session)
	req.Header.Set(saveHeader, "1")
	if response := serve(s, req); response.Code != http.StatusOK {
		t.Fatalf("save HTTP %d: %.500s", response.Code, response.Body.String())
	}
	page, err := st.WikiPage(id)
	if err != nil || page.Body != body {
		t.Fatalf("document not stored intact: version=%d size=%d err=%v", page.Version, len(page.Body), err)
	}
	view := asBrowser("GET", "/ui?screen="+url.QueryEscape(wikiScreen+":view:"+id), "", session)
	if response := serve(s, view); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), `<img class="wiki-inline-image" src="`+imgURL+`"`) {
		t.Fatalf("image not rendered intact: HTTP %d", response.Code)
	}
	list := asBrowser("GET", "/ui?screen="+url.QueryEscape(wikiScreen), "", session)
	if response := serve(s, list); response.Code != http.StatusOK || strings.Contains(response.Body.String(), imgURL) {
		t.Fatalf("page list sent screenshot payload: HTTP %d", response.Code)
	}
	page.Body = "Следующая версия."
	if err := st.SaveWikiPage(page); err != nil {
		t.Fatal(err)
	}
	if err := st.RestoreWiki(id, 2, 1); err != nil {
		t.Fatal(err)
	}
	page, err = st.WikiPage(id)
	if err != nil || page.Version != 3 || page.Body != body {
		t.Fatalf("document not restored intact: version=%d size=%d err=%v", page.Version, len(page.Body), err)
	}

	_, target := testServer(t)
	batch, err := st.ExportPersonalSync(t.Context(), "target")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	var decoded store.PersonalSyncBatch
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, err := target.ApplyPersonalSync(t.Context(), "source", decoded); err != nil {
		t.Fatal(err)
	}
	page, err = target.WikiPage(id)
	if err != nil || page.Body != body {
		t.Fatalf("document not synced intact: size=%d err=%v", len(page.Body), err)
	}
}
