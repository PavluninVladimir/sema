package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/auth"
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/PavluninVladimir/sema/server/internal/workspace"
)

type transferFixture struct {
	source, destination  *store.Store
	sourceAPI, targetAPI *httptest.Server
	desk, owner, space   string
}

func testTransfer(t *testing.T) transferFixture {
	t.Helper()
	source, src := testServer(t)
	target, dst := testServer(t)
	f := transferFixture{source: src, destination: dst, desk: "test-desk-" + strings.Repeat("x", 40)}
	t.Setenv(auth.DeskTokenEnv, f.desk)
	_, err := auth.TakeDeskToken()
	sdCheck(t, err)
	t.Cleanup(func() { t.Setenv(auth.DeskTokenEnv, ""); _, _ = auth.TakeDeskToken() })
	sdCheck(t, dst.InitWorkspaceOwner(func(token string) error { f.owner = token; return nil }))
	f.sourceAPI = httptest.NewServer(source.Handler())
	f.targetAPI = httptest.NewTLSServer(target.Handler())
	t.Cleanup(f.sourceAPI.Close)
	t.Cleanup(f.targetAPI.Close)
	var member workspace.Membership
	f.targetCall(t, http.MethodGet, "/api/workspaces/v1/self", nil, http.StatusOK, &member)
	f.space = member.Workspace
	if f.space == "" || member.Role != workspace.Owner {
		t.Fatal("у цели нет владельца")
	}
	return f
}

func transferCall(t *testing.T, server *httptest.Server, token, method, path string, body any, status int, out any) []byte {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		sdCheck(t, err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bytes.NewReader(raw))
	sdCheck(t, err)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		if path == "/api/action" {
			req.Header.Set("X-Sema-Layout", "desk")
		}
	}
	resp, err := server.Client().Do(req)
	sdCheck(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	sdCheck(t, err)
	if resp.StatusCode != status {
		t.Fatalf("%s %s: HTTP %d, ожидали %d, ответ %q", method, path, resp.StatusCode, status, data[:min(len(data), 512)])
	}
	if out != nil {
		sdCheck(t, json.Unmarshal(data, out))
	}
	return data
}

func (f transferFixture) sourceCall(t *testing.T, method, path string, in any, status int, out any) []byte {
	t.Helper()
	return transferCall(t, f.sourceAPI, f.desk, method, "/api/desk/transfer/v1/"+path, in, status, out)
}

func (f transferFixture) targetCall(t *testing.T, method, path string, in any, status int, out any) []byte {
	t.Helper()
	return transferCall(t, f.targetAPI, f.owner, method, path, in, status, out)
}

func (f transferFixture) path() string { return "/api/workspaces/v1/" + f.space + "/transfers" }

func (f transferFixture) plan(t *testing.T, sections []string) store.TransferPlan {
	t.Helper()
	var source store.TransferSource
	f.sourceCall(t, http.MethodGet, "source", nil, http.StatusOK, &source)
	var intent store.TransferIntent
	f.targetCall(t, http.MethodPost, f.path(), map[string]any{"source_workspace": source.Workspace, "sections": sections}, http.StatusOK, &intent)
	var plan store.TransferPlan
	raw := f.sourceCall(t, http.MethodPost, "plans", map[string]any{
		"transfer_id": intent.ID, "destination_workspace": intent.Destination, "sections": intent.Sections, "expires_at": intent.Expires,
	}, http.StatusOK, &plan)
	if strings.Contains(string(raw), "Синтетический") || intent.State != "prepared" || plan.Destination != f.space || plan.Source != source.Workspace {
		t.Fatal("небезопасная или чужая опись")
	}
	return plan
}

func (f transferFixture) confirm(t *testing.T, plan store.TransferPlan) store.TransferBundle {
	t.Helper()
	f.targetCall(t, http.MethodPost, f.path()+"/"+plan.ID+"/confirm", map[string]any{
		"revision": plan.Revision, "digest": plan.Digest, "confirmed": true,
	}, http.StatusOK, nil)
	var b store.TransferBundle
	f.sourceCall(t, http.MethodPost, "plans/"+plan.ID+"/export", map[string]any{"revision": plan.Revision, "confirmed": true}, http.StatusOK, &b)
	return b
}

func (f transferFixture) apply(t *testing.T, b store.TransferBundle, status int) store.TransferReceipt {
	t.Helper()
	var receipt store.TransferReceipt
	var out any
	if status == http.StatusOK {
		out = &receipt
	}
	f.targetCall(t, http.MethodPut, f.path()+"/"+b.ID, store.TransferApplyRequest{Confirmed: true, Bundle: b}, status, out)
	return receipt
}

func TestWorkspaceTransferRoundTrip(t *testing.T) {
	f := testTransfer(t)
	sdCheck(t, f.source.CreatePersonalProject("sample-project", "Синтетический проект"))
	sdCheck(t, f.source.SavePersonalTask(store.PersonalTask{ID: "sample-task", Title: "Синтетический результат", Project: "sample-project", Done: true}))
	sdCheck(t, f.source.SaveWikiPage(store.WikiPage{ID: "sample-note", Title: "Синтетический отчёт", Body: "Текст для проверки переноса", Project: "sample-project"}))
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	sdCheck(t, f.source.SaveCalendarEvent(calendar.Event{ID: "sample-event", Calendar: "local", Title: "Синтетический звонок",
		Start: start, End: start.Add(time.Hour), Place: "KEEP_PRIVATE", Notes: "KEEP_PRIVATE", Attendees: []string{"fixture@example.test"}}))
	sdCheck(t, f.source.SaveCalendarEvent(calendar.Event{ID: "sample-remote", Calendar: "ews:fixture", Title: "KEEP_PRIVATE", Start: start, End: start.Add(time.Hour)}))
	sdCheck(t, f.source.SaveWikiPage(store.WikiPage{ID: "sample-secret", Title: "Синтетический пароль", Body: "Authorization: Bearer " + strings.Repeat("x", 40)}))
	sdCheck(t, f.destination.SavePersonalTask(store.PersonalTask{ID: "target-task", Title: "Добрать тестовые данные"}))
	sections := []string{"calendar", "notes", "tasks"}
	plan := f.plan(t, sections)
	if len(plan.Sections) != 3 || plan.Sections[0].Count != 1 || plan.Sections[1].Count != 1 || plan.Sections[2].Count != 1 {
		t.Fatalf("неверные счётчики: %+v", plan.Sections)
	}
	if rows, err := f.destination.PersonalTasks(true); err != nil || len(rows) != 0 {
		t.Fatal("первая привязка скопировала содержимое")
	}
	f.sourceCall(t, http.MethodPost, "plans/"+plan.ID+"/export", map[string]any{"revision": plan.Revision}, http.StatusBadRequest, nil)
	b := f.confirm(t, plan)
	raw, err := json.Marshal(b)
	sdCheck(t, err)
	if strings.Contains(string(raw), "KEEP_PRIVATE") || strings.Contains(string(raw), "Bearer") || len(b.Projects) != 1 || len(b.Notes) != 1 {
		t.Fatal("в пакете лишний текст")
	}
	first := f.apply(t, b, http.StatusOK)
	second := f.apply(t, b, http.StatusOK)
	third := f.apply(t, f.confirm(t, f.plan(t, sections)), http.StatusOK)
	one := store.TransferCounts{Tasks: 1, Calendar: 1, Notes: 1}
	if first.Inserted != one || second.Inserted != one || third.Duplicates != one || third.Inserted != (store.TransferCounts{}) {
		t.Fatal("повтор изменил количество данных")
	}
	rows, err := f.destination.PersonalTasks(true)
	sdCheck(t, err)
	if len(rows) != 1 || rows[0].ID == b.Tasks[0].SourceID || rows[0].Project == b.Tasks[0].Project {
		t.Fatal("нет назначенных получателем идентификаторов")
	}
	var rolled store.TransferReceipt
	f.targetCall(t, http.MethodPost, f.path()+"/"+third.ID+"/rollback", map[string]bool{"confirmed": true}, http.StatusOK, &rolled)
	if rows, err := f.destination.PersonalTasks(true); err != nil || len(rows) != 1 {
		t.Fatal("откат чтения дублей удалил прежнюю запись")
	}
	f.targetCall(t, http.MethodPost, f.path()+"/"+first.ID+"/rollback", map[string]bool{"confirmed": true}, http.StatusOK, &rolled)
	if rolled.State != "rolled_back" {
		t.Fatal(rolled.State)
	}
	rows, err = f.destination.PersonalTasks(false)
	sdCheck(t, err)
	events, err := f.destination.CalendarEvents(start, start.Add(time.Hour))
	sdCheck(t, err)
	notes, err := f.destination.WikiPages("", "")
	sdCheck(t, err)
	if len(rows) != 1 || rows[0].ID != "target-task" || len(events) != 0 || len(notes) != 0 {
		t.Fatal("откат нарушил изоляцию")
	}
}

func TestWorkspaceTransferRevocationAndConflict(t *testing.T) {
	f := testTransfer(t)
	task := store.PersonalTask{ID: "sample-task", Title: "Синтетический первоначальный"}
	sdCheck(t, f.source.SavePersonalTask(task))
	plan := f.plan(t, []string{"tasks"})
	task.Version, task.Title = 1, "Синтетический исправленный"
	sdCheck(t, f.source.SavePersonalTask(task))
	payload := map[string]any{"revision": plan.Revision, "confirmed": true}
	f.sourceCall(t, http.MethodPost, "plans/"+plan.ID+"/export", payload, http.StatusConflict, nil)
	plan = f.plan(t, []string{"tasks"})
	payload["revision"] = plan.Revision
	for _, mode := range []string{store.ProfileLocal, store.ProfileHybrid} {
		sdCheck(t, f.source.SetProfileMode(mode))
		f.sourceCall(t, http.MethodPost, "plans/"+plan.ID+"/export", payload, http.StatusForbidden, nil)
	}
	sdCheck(t, f.source.SetProfileMode(store.ProfileNormal))
	f.sourceCall(t, http.MethodDelete, "plans/"+plan.ID, nil, http.StatusNoContent, nil)
	f.sourceCall(t, http.MethodPost, "plans/"+plan.ID+"/export", payload, http.StatusForbidden, nil)
	b := f.confirm(t, f.plan(t, []string{"tasks"}))
	wrong := b
	wrong.Tasks = append([]store.TransferTask{}, b.Tasks...)
	wrong.Tasks[0].Title = "Подменённый образец"
	f.apply(t, wrong, http.StatusConflict)
	r := f.apply(t, b, http.StatusOK)
	tasks, err := f.destination.PersonalTasks(false)
	sdCheck(t, err)
	tasks[0].Title = "Изменение на принимающей стороне"
	sdCheck(t, f.destination.SavePersonalTask(tasks[0]))
	f.targetCall(t, http.MethodPost, f.path()+"/"+r.ID+"/rollback", map[string]bool{"confirmed": true}, http.StatusConflict, nil)
	stored, err := f.destination.PersonalTask(tasks[0].ID)
	sdCheck(t, err)
	if stored.Title != tasks[0].Title {
		t.Fatal("откат перезаписал правки")
	}

	sdCheck(t, f.source.SavePersonalTask(store.PersonalTask{ID: "a-new-task", Title: "Синтетический новый результат"}))
	next := f.confirm(t, f.plan(t, []string{"tasks"}))
	f.apply(t, next, http.StatusConflict)
	if tasks, err := f.destination.PersonalTasks(false); err != nil || len(tasks) != 1 {
		t.Fatal("конфликт не откатил изменения всего пакета")
	}
	owner, _ := f.destination.TokenByValue(f.owner)
	sdCheck(t, f.destination.RevokeToken(owner.ID))
	f.apply(t, next, http.StatusUnauthorized)
	if tasks, err := f.destination.PersonalTasks(false); err != nil || len(tasks) != 1 {
		t.Fatal("отозванное разрешение изменило данные")
	}
}

func TestWorkspaceTransferImportedRecordsAcceptNormalActions(t *testing.T) {
	f := testTransfer(t)
	start := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	sdCheck(t, f.source.CreatePersonalProject("legacy-project", "Синтетический проект"))
	sdCheck(t, f.source.SavePersonalTask(store.PersonalTask{ID: "legacy-task", Title: "Синтетическая задача", Project: "legacy-project"}))
	sdCheck(t, f.source.SaveCalendarEvent(calendar.Event{ID: "legacy-event", Calendar: "local", Title: "Синтетическая встреча", Start: start, End: start.Add(time.Hour)}))
	sdCheck(t, f.source.SaveWikiPage(store.WikiPage{ID: "legacy-note", Title: "Синтетическая заметка", Body: "Заметка переноса", Project: "legacy-project"}))
	bundle := f.confirm(t, f.plan(t, []string{"tasks", "calendar", "notes"}))
	receipt := f.apply(t, bundle, http.StatusOK)
	if receipt.Inserted != (store.TransferCounts{Tasks: 1, Calendar: 1, Notes: 1}) {
		t.Fatalf("неполный перенос: %+v", receipt)
	}
	projects, err := f.destination.PersonalProjects()
	sdCheck(t, err)
	tasks, err := f.destination.PersonalTasks(false)
	sdCheck(t, err)
	calendarRows, err := f.destination.CalendarEvents(start, start.Add(time.Hour))
	sdCheck(t, err)
	notes, err := f.destination.WikiPages("", "")
	sdCheck(t, err)
	if len(projects) != 1 || len(tasks) != 1 || len(calendarRows) != 1 || len(notes) != 1 {
		t.Fatal("импортированные записи недоступны")
	}
	project, task, event, note := projects[0], tasks[0], calendarRows[0], notes[0]
	if task.Project != project.ID || note.Project != project.ID {
		t.Fatal("импорт потерял связь с проектом")
	}
	action := func(req actionRequest) {
		t.Helper()
		transferCall(t, f.targetAPI, f.desk, http.MethodPost, "/api/action", req, http.StatusOK, nil)
	}
	action(actionRequest{
		Action: "personal_save", Target: personalTarget(task), Screen: personalScreen + "~edit:" + task.ID + "@" + project.ID,
		Params: map[string]string{"title": "Задача после правки", "project": project.ID, "status": "working"},
	})
	action(actionRequest{
		Action: "calendar_save", Target: fmt.Sprintf("%s.%d", event.ID, event.Revision), Screen: "calendar:edit~" + event.ID,
		Params: map[string]string{"title": "Встреча после правки", "zone": event.Zone, "start_date": "2026-12-27", "start_time": "08:00", "end_date": "2026-12-27", "end_time": "09:00"},
	})
	action(actionRequest{
		Action: "desk_wiki_save", Target: fmt.Sprintf("%s~%d", note.ID, note.Version), Screen: wikiScreen + ":edit:" + note.ID + "@" + project.ID,
		Params: map[string]string{"title": "Заметка после правки", "body": note.Body, "project": project.ID},
	})
	f.targetCall(t, http.MethodPost, f.path()+"/"+receipt.ID+"/rollback", map[string]bool{"confirmed": true}, http.StatusConflict, nil)
	savedTask, err := f.destination.PersonalTask(task.ID)
	sdCheck(t, err)
	savedEvent, err := f.destination.CalendarEvent(event.ID)
	sdCheck(t, err)
	savedNote, err := f.destination.WikiPage(note.ID)
	sdCheck(t, err)
	if savedTask.Title != "Задача после правки" || savedTask.Project != project.ID || !savedTask.Started ||
		savedEvent.Title != "Встреча после правки" || !savedEvent.Start.Equal(start) ||
		savedNote.Title != "Заметка после правки" || savedNote.Project != project.ID {
		t.Fatal("результаты штатных действий не сохранились")
	}
}

func TestWorkspaceTransferNearBodyLimit(t *testing.T) {
	f := testTransfer(t)
	var source store.TransferSource
	f.sourceCall(t, http.MethodGet, "source", nil, http.StatusOK, &source)
	// Identifiers below have the same encoded length as actual plan identifiers.
	const id = "00000000-0000-0000-0000-000000000000"
	b := store.TransferBundle{
		TransferIdentity: store.TransferIdentity{ID: id, Source: source.Workspace, Destination: f.space},
		TransferVersion:  store.TransferVersion{Revision: id, Digest: strings.Repeat("0", 64)},
		Sections:         []string{"notes"},
		Projects:         []store.TransferProject{},
		Tasks:            []store.TransferTask{},
		Calendar:         []store.TransferCalendar{},
	}
	body := strings.Repeat("sample ", (128<<10)/len("sample "))
	for i := range 32 {
		b.Notes = append(b.Notes, store.TransferNote{SourceID: fmt.Sprintf("large-note-%02d", i), Title: "Синтетическая заметка", Body: body})
	}
	raw, err := json.Marshal(store.TransferApplyRequest{Confirmed: true, Bundle: b})
	sdCheck(t, err)
	last := &b.Notes[len(b.Notes)-1]
	last.Body = last.Body[:len(last.Body)-(len(raw)-store.TransferMaxBytes+16)]
	for _, note := range b.Notes {
		sdCheck(t, f.source.SaveWikiPage(store.WikiPage{ID: note.SourceID, Title: note.Title, Body: note.Body}))
	}
	bundle := f.confirm(t, f.plan(t, []string{"notes"}))
	receipt := f.apply(t, bundle, http.StatusOK)
	if receipt.Inserted.Notes != len(b.Notes) {
		t.Fatalf("пакет на границе лимита импортирован частично: %+v", receipt)
	}
}
