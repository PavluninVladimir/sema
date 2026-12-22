package ews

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
)

func TestDeskMoveExchange(t *testing.T) {
	for _, test := range []struct {
		name, role, version string
		series, notify, ok  bool
	}{
		{"occurrence", "Organizer", "v1", false, true, true}, {"series", "Organizer", "v1", true, true, true}, {"stale", "Organizer", "other", true, true, false}, {"guest", "Accept", "v1", false, true, false}, {"unconfirmed invitations", "Organizer", "v1", false, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				q := string(b)
				fmt.Fprint(w, "<Envelope><Body>")
				if strings.Contains(q, "<m:GetItem>") {
					id, kind, day, version := "selected", "Occurrence", "22", test.version
					if strings.Contains(q, `RecurringMasterItemId OccurrenceId="selected"`) {
						id, kind, day, version = "master", "RecurringMaster", "01", "v2"
					}
					fmt.Fprintf(w, `<GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><CalendarItem><ItemId Id="%s" ChangeKey="%s"/><Start>2026-12-%sT09:00:00Z</Start><End>2026-12-%sT10:00:00Z</End><MyResponseType>%s</MyResponseType><IsMeeting>true</IsMeeting><UID>abc</UID><CalendarItemType>%s</CalendarItemType></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse>`, id, version, day, day, test.role, kind)
				} else if strings.Contains(q, "<m:UpdateItem ") {
					writes.Add(1)
					ref, day := `Id="selected" ChangeKey="v1"`, "22"
					if test.series {
						ref, day = `Id="master" ChangeKey="v2"`, "01"
					}
					for _, want := range []string{ref, "2026-12-" + day + "T09:30:00Z", "2026-12-" + day + "T10:30:00Z", "NeverOverwrite", "SendToAllAndSaveCopy"} {
						if !strings.Contains(q, want) {
							t.Errorf("missing %s", want)
						}
					}
					fmt.Fprint(w, `<UpdateItemResponse><ResponseMessages><UpdateItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></UpdateItemResponseMessage></ResponseMessages></UpdateItemResponse>`)
				} else {
					t.Error("wrong operation")
				}
				fmt.Fprint(w, "</Body></Envelope>")
			}))
			defer srv.Close()
			c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			st := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
			err = c.Reschedule(context.Background(), RescheduleRequest{ID: "selected", UID: "abc", Version: "v1", OldStart: st, OldEnd: st.Add(time.Hour), Start: st.Add(time.Minute * 30), End: st.Add(time.Minute * 90), Series: test.series, Notify: test.notify})
			if (err == nil) != test.ok || (writes.Load() == 1) != test.ok {
				t.Fatal(err, writes.Load())
			}
		})
	}
}
