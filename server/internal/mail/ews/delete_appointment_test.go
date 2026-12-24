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

func TestDeleteAppointment(t *testing.T) {
	for _, tc := range []struct {
		name, role, kind, send string
		meeting, loss          bool
	}{
		{"guest", "Accept", "Single", "SendToNone", true, false},
		{"one-occurrence", "Tentative", "Occurrence", "SendToNone", true, false},
		{"organizer", "Organizer", "Exception", "SendToAllAndSaveCopy", true, false},
		{"private", "Organizer", "Single", "SendToNone", false, false},
		{"lost", "Organizer", "Single", "SendToAllAndSaveCopy", true, true},
		{"stale", "Organizer", "Single", "", true, false},
		{"role-change", "Organizer", "Single", "", true, false},
		{"master", "Organizer", "RecurringMaster", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				q := string(b)
				if strings.Contains(q, "<m:GetItem>") {
					rev := "v1"
					if tc.name == "stale" {
						rev = "v2"
					}
					fmt.Fprintf(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><CalendarItem><ItemId Id="selected" ChangeKey="%s"/><Start>2026-12-24T11:00:00Z</Start><End>2026-12-24T12:00:00Z</End><MyResponseType>%s</MyResponseType><IsMeeting>%t</IsMeeting><UID>abc</UID><CalendarItemType>%s</CalendarItemType></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`, rev, tc.role, tc.meeting, tc.kind)
					return
				}
				writes.Add(1)
				if !strings.Contains(q, `<m:DeleteItem DeleteType="MoveToDeletedItems" SendMeetingCancellations="`+tc.send+`"><m:ItemIds><t:ItemId Id="selected" ChangeKey="v1"/></m:ItemIds></m:DeleteItem>`) {
					t.Error("wrong target, scope or cancellation mode")
				}
				if !tc.loss {
					fmt.Fprint(w, `<Envelope><Body><DeleteItemResponse><ResponseMessages><DeleteItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode></DeleteItemResponseMessage></ResponseMessages></DeleteItemResponse></Body></Envelope>`)
				}
			}))
			defer srv.Close()
			c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
			req := DeleteAppointmentRequest{ID: "selected", Version: "v1", UID: "abc", Start: start, End: start.Add(time.Hour), Response: tc.role, Kind: tc.kind, Organizer: tc.role == "Organizer", Meeting: tc.meeting}
			if tc.name == "role-change" {
				req.Organizer = false
				req.Response = "Accept"
			}
			if tc.name == "master" {
				req.Kind = "Occurrence"
			}
			err = c.DeleteAppointment(context.Background(), req)
			var want int32
			if tc.send != "" {
				want = 1
			}
			if writes.Load() != want || (err == nil) != (want == 1 && !tc.loss) {
				t.Fatalf("writes %d, err %v", writes.Load(), err)
			}
		})
	}
}
