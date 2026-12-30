package api

import (
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPersonalSignalMeetingForm(t *testing.T) {
	s, st := testServer(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	e := calendar.Event{ID: "EV", Calendar: "local", Title: "Сверка", Start: now.Add(time.Hour), End: now.Add(2 * time.Hour)}
	check(st.SaveCalendarEvent(e))
	task := store.PersonalTask{ID: "ABC", Title: "Проверить"}
	check(st.SavePersonalTask(task))
	check(st.BindMeeting(store.MeetingKey{Source: e.Calendar, Event: e.ID}, "", e.Title, 0, []string{task.ID}))
	d, err := s.buildScreen(personalScreen+"~edit:"+task.ID, "", "", 0)
	check(err)
	form := d.Components[1]
	found := false
	for _, f := range form.Fields {
		if f.Name == "signal_event" && len(f.Options) == 2 && f.Options[1] == e.ID && strings.Contains(f.OptionLabels[1], e.Title) {
			found = true
		}
	}
	if !found {
		t.Fatal("meeting picker missing")
	}
	for _, p := range []map[string]string{{"signal_minutes": "10"}, {"signal_event": "EV", "signal_date": "2099-01-01"}, {"signal_event": "EV", "signal_minutes": "-3"}, {"signal_event": "EV", "signal_minutes": "10081"}} {
		if _, err := s.parseSignal(p, ""); err == nil {
			t.Fatal(p)
		}
	}
	req := actionRequest{Action: "personal_save", Target: form.Submit.Target, Params: map[string]string{"title": task.Title, "signal_event": e.ID, "signal_minutes": "15"}}
	_, err = s.execute(req)
	check(err)
	list, err := st.PersonalSignals()
	check(err)
	if len(list[task.ID]) != 1 || list[task.ID][0].At != e.Start.Unix()-900 || !strings.Contains(signalLabel(list[task.ID][0]), "15 мин") {
		t.Fatal(list)
	}
}
