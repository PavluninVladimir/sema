package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskInvitationsAcrossYear(t *testing.T) {
	s, st := testServer(t)
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.Local)
	s.calendarNow = func() time.Time { return now }
	acc, calls, _ := demoExchange(t, now)
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	k := deskMailboxKey(acc.Name, s.eng.DeskMailConfigs()[acc.Name])
	k.from, k.to = meetingPeriod(now, now)
	var events []calendar.Event
	for i, day := range []int{11, 13, 19, 19, 21} {
		at := time.Date(2027, 1, day, 10, 0, 0, 0, time.Local)
		e := calendar.Event{ID: fmt.Sprintf("ews-%d", i), Calendar: "ews:" + acc.Name, Title: "Встреча", Start: at, End: at.Add(time.Hour), RemoteID: fmt.Sprintf("remote-%d", i), RemoteVersion: "version", ExchangeMeeting: true, InviteStatus: "NoResponseReceived"}
		if i >= 3 {
			e.InviteStatus = "Accept"
		}
		events = append(events, e)
	}
	s.deskData.meetings.entries = map[deskSourceKey]*deskResult[calendar.Event]{k: {items: events, loaded: time.Now(), attempt: time.Now()}}
	for _, date := range []string{"2026-12-25", "2027-01-11"} {
		var doc Document
		doc.deskLive = true
		if err := s.calendarRange(&doc, "calendar:week", date, true); err != nil {
			t.Fatal(err)
		}
		agenda := doc.Components[0].Children[2]
		pending, regular, conflicts := 0, 0, 0
		for _, day := range agenda.Children {
			for _, e := range day.Children {
				if e.Style == "invitation" && e.Tint == "NoResponseReceived" {
					pending++
				}
				if day.Style != "invitation-day" {
					regular++
				}
				if day.ID == "2027-01-19" {
					conflicts++
				}
			}
		}
		if pending != 3 || conflicts != 2 || (date == "2026-12-25" && regular != 0) || (date == "2027-01-11" && regular != 2) || calls.Load() != 0 {
			t.Fatalf("%s pending=%d regular=%d conflict rows=%d requests=%d", date, pending, regular, conflicts, calls.Load())
		}
	}
}
