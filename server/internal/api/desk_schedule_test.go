package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/store"
)

func TestDeskScheduleForty(t *testing.T) {
	s, st := testServer(t)
	var batches, rosters, searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		q := string(data)
		fmt.Fprint(w, "<Envelope><Body>")
		switch {
		case strings.Contains(q, "<m:ResolveNames "):
			searches.Add(1)
			if !strings.Contains(q, ">iva</m:UnresolvedEntry>") {
				t.Error("wrong fragment")
			}
			fmt.Fprint(w, `<ResolveNamesResponse><ResponseMessages><ResolveNamesResponseMessage ResponseClass="Warning"><ResponseCode>ErrorNameResolutionMultipleResults</ResponseCode><ResolutionSet><Resolution><Mailbox><Name>Иван Петров</Name><EmailAddress>ivan@example.org</EmailAddress></Mailbox></Resolution></ResolutionSet></ResolveNamesResponseMessage></ResponseMessages></ResolveNamesResponse>`)
		case strings.Contains(q, "<m:GetItem>"):
			rosters.Add(1)
			if !strings.Contains(q, "calendar:OptionalAttendees") || strings.Contains(q, "item:Body") {
				t.Error("unexpected roster shape")
			}
			fmt.Fprint(w, `<GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><Items><CalendarItem><ItemId Id="m1" ChangeKey="v1"/><Organizer><Mailbox><Name>Анна</Name><EmailAddress>host@example.org</EmailAddress></Mailbox></Organizer><RequiredAttendees>`)
			for i := 0; i < 38; i++ {
				fmt.Fprintf(w, "<Attendee><Mailbox><EmailAddress>user%d@example.org</EmailAddress></Mailbox></Attendee>", i)
			}
			fmt.Fprint(w, "</RequiredAttendees><OptionalAttendees><Attendee><Mailbox><EmailAddress>ME@example.org</EmailAddress></Mailbox></Attendee><Attendee><Mailbox><EmailAddress>HOST@example.org</EmailAddress></Mailbox></Attendee><Attendee><Mailbox><EmailAddress>last@example.org</EmailAddress></Mailbox></Attendee></OptionalAttendees></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse>")
		case strings.Contains(q, "GetUserAvailabilityRequest"):
			batches.Add(1)
			n := strings.Count(q, "<t:MailboxData>")
			if n > 32 || !strings.Contains(q, "MergedOnly") || strings.Contains(q, "Detailed") {
				t.Error("privacy or batch size")
			}
			fmt.Fprint(w, "<GetUserAvailabilityResponse><FreeBusyResponseArray>")
			for i := 0; i < n; i++ {
				c := "0"
				if n == 8 {
					c = "2"
				}
				if n == 32 && i == 3 {
					c = "4"
				}
				fmt.Fprintf(w, `<FreeBusyResponse><ResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></ResponseMessage><FreeBusyView><MergedFreeBusy>%s</MergedFreeBusy></FreeBusyView></FreeBusyResponse>`, strings.Repeat(c, 96))
			}
			fmt.Fprint(w, "</FreeBusyResponseArray></GetUserAvailabilityResponse>")
		default:
			t.Error("unexpected EWS operation")
		}
		fmt.Fprint(w, "</Body></Envelope>")
	}))
	defer srv.Close()
	box := &store.Account{Name: "Тест", Email: "me@example.org", Kind: store.AccountKindEWS, EWSURL: srv.URL + "/EWS/Exchange.asmx", EWSAuth: "basic", Login: "me@example.org", Password: "dummy"}
	if err := st.SaveAccounts([]*store.Account{box}); err != nil {
		t.Fatal(err)
	}
	s.dropMenu()
	ctx := context.Background()
	for _, account := range []string{"", box.Name} {
		a := s.deskAssist(ctx, deskQuestion{Op: "people", Screen: "calendar-event", Account: account, Query: "iva"})
		if len(a.Sources) != 1 || a.Sources[0].Email != "ivan@example.org" {
			t.Fatal(a)
		}
	}
	s.deskAssist(ctx, deskQuestion{Op: "people", Query: "iva", Account: "unknown"})
	if searches.Load() != 2 {
		t.Fatal("directory escaped mailbox")
	}
	start := time.Now().Truncate(time.Hour)
	ev := calendar.Event{ID: "ews-local", RemoteID: "m1", RemoteVersion: "v1", Calendar: "ews:" + box.Name, Start: start, End: start.Add(time.Hour), ExchangeMeeting: true, InviteStatus: "NoResponseReceived"}
	k := deskMailboxKey(box.Name, s.eng.DeskMailConfigs()[box.Name])
	k.from, k.to = meetingPeriod(s.calendarTime(), start)
	s.deskData.meetings.entries = map[deskSourceKey]*deskResult[calendar.Event]{k: {loaded: time.Now(), items: []calendar.Event{ev}}}
	q := deskQuestion{Op: "schedule", Account: box.Name, Day: start.Format(time.DateOnly), Fields: map[string]string{"event": ev.ID, "version": "stale"}}
	if a := s.deskAssist(ctx, q); a.Status == "" || rosters.Load() != 0 {
		t.Fatal("stale")
	}
	q.Fields["version"] = meetingStamp(ev)
	a := s.deskAssist(ctx, q)
	if a.Status != "" || len(a.Sources) != 40 || a.Sources[0].Title != "Анна" || a.Sources[3].Slots != strings.Repeat("4", 96) || a.Sources[39].Email != "last@example.org" || a.Sources[39].Slots != strings.Repeat("2", 96) || batches.Load() != 2 {
		t.Fatal(a.Status, len(a.Sources), batches.Load())
	}
	q.Fields["extra_only"] = "true"
	q.Events = []deskCitation{{Email: "extra@example.org"}}
	if extra := s.deskAssist(ctx, q); len(extra.Sources) != 1 || rosters.Load() != 1 || batches.Load() != 3 {
		t.Fatal(extra)
	}
}
