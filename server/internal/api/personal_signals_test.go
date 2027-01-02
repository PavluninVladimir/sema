package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestPersonalSignalUI(t *testing.T) {
	s, st := testServer(t)
	d := &store.PushSubscription{Endpoint: "https://example.org/device", P256dh: "key", Auth: "auth", Agent: "Мой телефон"}
	if err := st.SavePushSubscription(d); err != nil {
		t.Fatal(err)
	}
	doc, err := s.buildScreen(personalScreen+"~new", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	if !strings.Contains(string(b), "signal_time") || !strings.Contains(string(b), "Мой телефон") {
		t.Fatal("нет выбора времени или подписки")
	}
	req := actionRequest{Action: "personal_save", Target: doc.Components[1].Submit.Target, Params: map[string]string{"title": "Встреча", "signal_date": "2099-12-05", "signal_time": "13:15:32", "signal_mode": "push:" + strconv.FormatInt(d.ID, 10)}}
	if _, err := s.execute(req); err != nil {
		t.Fatal(err)
	}
	doc, err = s.buildScreen(personalScreen, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(doc)
	if !strings.Contains(string(b), "13:15:32") {
		t.Fatal("время отсутствует в списке")
	}
	a, n, err := st.FireSignal(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || n == nil || a.Device != d.ID {
		t.Fatal(a, n, err)
	}
	for _, op := range []string{"personal_signal_later", "personal_signal_stop"} {
		if _, err = s.execute(actionRequest{Action: op, Screen: personalScreen, Target: strconv.FormatInt(a.ID, 10)}); err != nil {
			t.Fatal(err)
		}
	}
	if all, err := st.PersonalSignals(); err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
}

func TestPersonalSignalDeskSchedule(t *testing.T) {
	s, st := testServer(t)
	task := store.PersonalTask{ID: "ABCD", Title: "Документ", NewSignal: &store.PersonalSignal{At: time.Now().Unix() + 600, Zone: "UTC", Mode: "alarm"}}
	if err := st.SavePersonalTask(task); err != nil {
		t.Fatal(err)
	}
	task.Version = 1
	task.NewSignal.Mode = "system"
	task.NewSignal.At += 60
	if err := st.SavePersonalTask(task); err != nil {
		t.Fatal(err)
	}
	read := func() [][3]int64 {
		d, err := s.buildScreenForPhone(personalScreen, "", "", 0, false, false, deskLayout)
		if err != nil || d.DeskSignals == nil {
			t.Fatal("нет расписания Desk", err)
		}
		return *d.DeskSignals
	}
	if a := read(); len(a) != 2 || a[0][2] != 1 || a[1][2] != 0 || a[1][1] != task.NewSignal.At {
		t.Fatal(a)
	}
	web, err := s.buildScreen(personalScreen, "", "", 0)
	if err != nil || web.DeskSignals != nil {
		t.Fatal("очередь вне Desk", err)
	}
	if err = st.DeletePersonalTask(task.ID, 2); err != nil {
		t.Fatal(err)
	}
	if a := read(); len(a) != 0 {
		t.Fatal(a)
	}
}
