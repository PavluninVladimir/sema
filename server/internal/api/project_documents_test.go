package api

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestProjectDocumentsOwnerScreens(t *testing.T) {
	s, st := testServer(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreatePersonalProject("p1", "Один"))
	must(st.CreatePersonalProject("p2", "Два"))
	m := &store.Message{MessageID: "archive@test", Account: "проба", Date: time.Now(), Status: store.StatusInboxOK, Direction: "in"}
	must(st.InsertMessage(m))
	doc := &store.Attachment{Filename: "архив.docx", Extracted: "заказ Перов", Path: filepath.Join(t.TempDir(), "blob"), MIME: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}
	const original = "original-binary"
	must(os.WriteFile(doc.Path, []byte(original), 0600))
	sheet := &store.Attachment{Filename: "счёт.xlsx", Extracted: "заказ Самойлов", MessageID: m.ID}
	private := &store.Attachment{Filename: "закрыто.pdf", Extracted: "заказ Захаров"}
	for _, a := range []*store.Attachment{doc, sheet, private} {
		must(st.InsertAttachment(a))
	}
	must(st.LinkMailProject("p1", m.ID, []int64{sheet.ID}))
	must(st.IndexProjectDocument("p2", private, private.Extracted))
	open := func(screen string, opt screenOpt) string {
		t.Helper()
		d, err := s.buildScreenForPhone(screen, "", "", 50, false, false, opt)
		must(err)
		b, err := json.Marshal(d)
		must(err)
		return string(b)
	}
	pwa := func(o *screenOptions) { o.pwa = true }
	choose := hub + "files:choose@p1"
	search := hub + "files@p1"
	for _, opt := range []screenOpt{deskLayout, pwa} {
		if !strings.Contains(open(hub+"summary@p1", opt), search) || !strings.Contains(open(choose, opt), "архив.docx") || strings.Contains(open(choose, opt), "счёт.xlsx") {
			t.Fatal("неверный список файлов")
		}
	}
	id := strconv.FormatInt(doc.ID, 10)
	add := actionRequest{Action: "knowledge_project_file", Screen: choose, Target: id}
	if _, err := s.execute(add); err == nil {
		t.Fatal("импорт без прав")
	}
	add.owner = true
	if _, err := s.execute(add); err == nil {
		t.Fatal("импорт без клиента владельца")
	}
	add.pwa = true
	redirect, err := s.execute(add)
	must(err)
	if redirect != search {
		t.Fatal(redirect)
	}
	query := actionRequest{Action: "knowledge_project_query", Target: "p1", Screen: search, Params: map[string]string{"query": "заказ"}}
	if _, err := s.execute(query); err == nil {
		t.Fatal("поиск без прав")
	}
	form := url.Values{"action": {query.Action}, "target": {query.Target}, "screen": {search}, "query": {"заказ"}}
	request := httptest.NewRequest("POST", "/do", strings.NewReader(form.Encode()))
	request.RemoteAddr = "127.0.0.1:1111"
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	s.handleWebDo(w, request)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Самойлов") || !strings.Contains(w.Body.String(), "/api/files/"+id) || strings.Contains(w.Body.String(), "Захаров") {
		t.Fatal("поиск в PWA", w.Code, w.Body.String()[max(0, w.Body.Len()-450):])
	}
	query.owner = true
	query.desk = true
	result, err := s.execute(query)
	must(err)
	if strings.Contains(result, "заказ") {
		t.Fatal("запрос в URL")
	}
	for _, opt := range []screenOpt{deskLayout, pwa} {
		data := open(result, opt)
		if !strings.Contains(data, "Перов") || !strings.Contains(data, "Самойлов") || strings.Contains(data, "Захаров") || !strings.Contains(data, "$file") {
			t.Fatal("неверная область поиска", result)
		}
	}
	if !strings.Contains(open(result, deskLayout), "mail-parts-project") {
		t.Fatal("нет сохранения оригинала")
	}
	if strings.Contains(open(strings.Replace(result, "@p1", "@p2", 1), deskLayout), "Перов") {
		t.Fatal("подмена проекта")
	}
	for _, viewer := range []*Document{{}, {deskLive: true, guest: true}, {guest: true, pwaLive: true}} {
		if err := s.projectDocumentPage(viewer, "p1", ""); err == nil {
			t.Fatal("гостевой доступ")
		}
	}
	res := doRequest(s, "GET", "/api/files/"+id, "", "127.0.0.1:1234", "")
	if res.Code != 200 || res.Body.String() != original {
		t.Fatal("скачивание", res.Code)
	}
	must(st.UnlinkProjectMaterial("p1", "file", doc.ID))
	if data := open(result, deskLayout); strings.Contains(data, "Перов") || !strings.Contains(data, "устарел") {
		t.Fatal("не отозван предыдущий ответ")
	}
	result, err = s.execute(query)
	must(err)
	if data := open(result, pwa); strings.Contains(data, "Перов") || !strings.Contains(data, "Самойлов") {
		t.Fatal("снятие связи не сработало")
	}
}
