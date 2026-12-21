package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/secret"
	"github.com/PavluninVladimir/sema/server/internal/store"
	"testing"
	"time"
)

func TestDeskCalendarSnapshot(t *testing.T) {
	s, st := testServer(t)
	box, err := secret.New("calendar-snapshot-test-only-2026")
	if err != nil {
		t.Fatal(err)
	}
	st.UseSecretBox(box)
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local)
	acc, calls, denied := demoExchange(t, day)
	if err := st.SaveAccounts([]*store.Account{acc}); err != nil {
		t.Fatal(err)
	}
	s.calendarNow = func() time.Time { return day }
	s.dropMenu()
	k := deskMailboxKey(acc.Name, s.eng.DeskMailConfig(acc.Name))
	s.warmMeetings(k)
	read := func(target string) *Document {
		d, err := s.buildScreenForPhone(target, "", "", 0, false, false, deskLayout)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	const agenda = "calendar:agenda~2026-12-22"
	d := read(agenda)
	for i := 0; i < 200 && len(d.Components[0].Children) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
		d = read(agenda)
	}
	b := d.Components[0]
	if b.Style != "calendar-agenda" || b.ID != "2026-06-01" || b.Meta != "2027-06-01" || len(b.Children) != 1 || b.Children[0].ID != "2026-12-21" || len(b.Children[0].Children) != 3 {
		t.Fatal("missing initial snapshot", d.Subheading, b.Style, b.ID, b.Meta, len(b.Children))
	}
	for _, target := range []string{"calendar:day~2026-12-22", "calendar:day~2027-01-03", "calendar:week~2027-01-18", "calendar:month~2026-11-01", "calendar:day~2026-12-21", agenda} {
		read(target)
	}
	if calls.Load() != 1 || len(s.deskData.meetings.entries) != 1 {
		t.Fatal("reloaded on navigation", calls.Load())
	}
	t.Logf("warm-up + agenda + 6 date/scale switches: %d EWS calls", calls.Load())
	s.deskData.meetings = deskCache[calendar.Event]{}
	if len(read(agenda).Components[0].Children) != 1 || calls.Load() != 1 {
		t.Fatal("cold restore missed")
	}
	denied.Store(true)
	// Advance the scheduled refresh without waiting five minutes.
	cache := &s.deskData.meetings
	cache.mu.Lock()
	for _, v := range cache.entries {
		v.attempt = time.Now().Add(-k.interval)
	}
	cache.mu.Unlock()
	s.warmMeetings(k)
	from, to := meetingPeriod(day, day)
	var r deskResult[calendar.Event]
	for i := 0; i < 200; i++ {
		r = s.meetingData(k, from, to)
		if !r.loading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.problem == "" || len(r.items) != 3 || calls.Load() != 2 {
		t.Fatal("did not preserve stale result", r.problem, len(r.items), calls.Load())
	}
	denied.Store(false)
	// A successful empty response replaces even a previously populated snapshot.
	if err := st.SaveMeetingSnapshot("empty", "same", from, to, time.Now(), r.items); err != nil {
		t.Fatal(err)
	}
	if got, stamp := st.MeetingSnapshot("empty", "different", from, to); len(got) != 0 || !stamp.IsZero() {
		t.Fatal("crossed connection boundary")
	}
	if err := st.SaveMeetingSnapshot("empty", "same", from, to, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if got, stamp := st.MeetingSnapshot("empty", "same", from, to); len(got) != 0 || stamp.IsZero() {
		t.Fatal("lost empty snapshot")
	}
	if err := st.SaveMeetingSnapshot("empty", "same", from, to, time.Now().Add(-25*time.Hour), r.items); err != nil {
		t.Fatal(err)
	}
	if got, stamp := st.MeetingSnapshot("empty", "same", from, to); len(got) != 0 || !stamp.IsZero() {
		t.Fatal("expired snapshot restored")
	}
	if err := st.ForgetLiveCore(acc.Name); err != nil {
		t.Fatal(err)
	}
	s.deskData.meetings = deskCache[calendar.Event]{}
	if v := s.meetingData(k, from, to); len(v.items) > 0 || !v.loaded.IsZero() {
		t.Fatal("retained removed account")
	}
	for i := 0; i < 200 && s.meetingData(k, from, to).loading; i++ {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeskCalendarOvernight(t *testing.T) {
	d := time.Date(2026, 12, 31, 0, 0, 0, 0, time.Local)
	b := deskAgenda(d, d.AddDate(0, 0, 3), []calendar.Event{{ID: "week", AllDay: true, StartDate: "2026-12-30", EndDate: "2027-01-01"}, {ID: "overnight", Start: d.Add(23 * time.Hour), End: d.Add(25 * time.Hour)}, {ID: "midnight", Start: d.Add(time.Hour), End: d.AddDate(0, 0, 1)}})
	if len(b.Children) != 2 || len(b.Children[0].Children) != 3 || len(b.Children[1].Children) != 1 || b.Children[0].Children[1].Text != "23:00–24:00" || b.Children[1].Children[0].Text != "00:00–01:00" {
		t.Fatal("wrong day clipping", b)
	}
}
