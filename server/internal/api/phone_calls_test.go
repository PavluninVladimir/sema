package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPhoneSettingsKeepsDialOutsideSettingsSave(t *testing.T) {
	s, _ := testServer(t)
	doc, err := s.buildScreen(phoneCallsScreen, "", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	var options, dial *Component
	for i := range doc.Components {
		component := &doc.Components[i]
		switch component.ID {
		case "phone-options":
			options = component
		case "phone-outgoing":
			dial = component
		}
	}
	if options == nil || !options.Deferred {
		t.Fatal("настройки звонков отсутствуют в общей полосе сохранения")
	}
	if dial == nil || dial.Deferred || dial.Submit == nil || dial.Submit.Action != "phone_dial" {
		t.Fatal("исходящий звонок должен требовать отдельной кнопки")
	}
}

func TestPhoneRecordingRequiresOwnerAndServesOnlyCallTracks(t *testing.T) {
	s, _ := testServer(t)
	journal := s.eng.Phone().Journal
	rec, err := journal.Start("incoming", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Transcript("Собеседник", "Проверка"); err != nil {
		t.Fatal(err)
	}
	if err := rec.Finish(); err != nil {
		t.Fatal(err)
	}
	entries, err := journal.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("запись звонка отсутствует: %v", err)
	}
	path := "/api/phone/recording?id=" + entries[0].ID
	request := func(address, track string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path+"&track="+url.QueryEscape(track), nil)
		r.RemoteAddr = address
		w := httptest.NewRecorder()
		s.handlePhoneRecording(w, r)
		return w
	}
	if got := request("192.0.2.2:1000", "transcript.txt"); got.Code != http.StatusForbidden {
		t.Fatalf("внешний гость получил HTTP %d", got.Code)
	}
	if got := request("127.0.0.1:1000", "transcript.txt"); got.Code != http.StatusOK ||
		!strings.Contains(got.Body.String(), "Проверка") || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("запись недоступна хозяину: HTTP %d", got.Code)
	}
	if got := request("127.0.0.1:1000", "../call.json"); got.Code != http.StatusNotFound {
		t.Fatalf("неразрешённый файл: HTTP %d", got.Code)
	}
}

func TestPhoneAssignmentClaimRequiresExactActiveStepAndDoesNotRepeat(t *testing.T) {
	_, st := testServer(t)
	id, err := st.AddAssignment(&store.Assignment{Chat: 1, Goal: "Связаться с собеседником", State: store.AssignDraft},
		[]string{"Уточнить время", "Позвонить"})
	if err != nil {
		t.Fatal(err)
	}
	a, exists := st.Assignment(id)
	if !exists || len(a.Steps) != 2 {
		t.Fatal("поручение не создано")
	}
	step := a.Steps[1]
	request := store.AssignmentCall{Assignment: id, Step: step.N, StepText: step.Text, Number: "+12025550123", Purpose: "Назначить встречу"}
	if err := st.ScheduleAssignmentCall(request); err != nil {
		t.Fatal(err)
	}
	assertUnclaimed := func() {
		t.Helper()
		if call, claimed, err := st.ClaimAssignmentCall(id, step); call != nil || claimed || err != nil {
			t.Fatalf("звонок запущен раньше шага: %+v, %v, %v", call, claimed, err)
		}
	}
	assertUnclaimed()
	a.State = store.AssignActive
	if err := st.SaveAssignment(a); err != nil {
		t.Fatal(err)
	}
	assertUnclaimed()
	if err := st.FinishAssignStep(id, a.Steps[0].N, store.StepDone, "время согласовано"); err != nil {
		t.Fatal(err)
	}
	if call, claimed, err := st.ClaimAssignmentCall(id, step); call == nil || claimed || err != nil || *call != request {
		t.Fatalf("запуск шага: %+v, %v, %v", call, claimed, err)
	}
	if call, claimed, err := st.ClaimAssignmentCall(id, step); call != nil || !claimed || err != nil {
		t.Fatalf("повтор набора: %+v, %v, %v", call, claimed, err)
	}
}

func TestPhoneAccessAndDefaults(t *testing.T) {
	s, _ := testServer(t)
	options := s.eng.Phone().Options()
	if options.Auto || options.Cloud {
		t.Fatal("по умолчанию голосовой ответ и передача звука должны быть выключены")
	}
	guest := httptest.NewRequest(http.MethodGet, "/api/phone/media", nil)
	guest.RemoteAddr = "192.0.2.2:1000"
	if s.allowScreen(httptest.NewRecorder(), guest, phoneCallsScreen) {
		t.Fatal("настройки звонков доступны гостю")
	}
	for _, action := range []string{"save_phone_options", "phone_answer", "phone_hangup", "phone_dial", "phone_schedule", "phone_unschedule"} {
		if s.allowAction(httptest.NewRecorder(), guest, actionRequest{Action: action, Screen: "inbox"}) {
			t.Errorf("действие %s доступно без прав владельца", action)
		}
	}
	for _, tc := range []struct {
		address, site string
		want          int
	}{
		{"192.0.2.2:1000", "same-origin", http.StatusForbidden},
		{"127.0.0.1:1000", "cross-site", http.StatusForbidden},
		{"127.0.0.1:1000", "same-origin", http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/phone/media", nil)
		r.RemoteAddr = tc.address
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		s.handlePhoneMedia(w, r)
		if w.Code != tc.want {
			t.Errorf("страница разговора для %s (%s) вернула %d, ожидали %d", tc.address, tc.site, w.Code, tc.want)
		}
	}
}
