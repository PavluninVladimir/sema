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
)

func TestAppointmentGetsRosterWithBody(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		for _, field := range []string{`Version="Exchange2013_SP1"`, "item:ResponseObjects", "calendar:AllowNewTimeProposal", "item:Body", "calendar:Organizer", "calendar:RequiredAttendees", "calendar:OptionalAttendees"} {
			if !strings.Contains(string(b), field) {
				t.Error(field)
			}
		}
		fmt.Fprint(w, `<Envelope><Body><GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><CalendarItem><ItemId Id="m"/><Body>text</Body><AllowNewTimeProposal>false</AllowNewTimeProposal><Organizer><Mailbox><Name>Ольга</Name></Mailbox></Organizer><RequiredAttendees>`)
		for i := 0; i < 39; i++ {
			fmt.Fprintf(w, `<Attendee><Mailbox><EmailAddress>a%d@example.org</EmailAddress></Mailbox><ResponseType>Accept</ResponseType></Attendee>`, i)
		}
		fmt.Fprint(w, `</RequiredAttendees><OptionalAttendees><Attendee><Mailbox><Name>Анна</Name><RoutingType>EX</RoutingType><EmailAddress>/o=corp</EmailAddress></Mailbox></Attendee></OptionalAttendees></CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse></Body></Envelope>`)
	}))
	defer srv.Close()
	c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := c.DeskAppointment(context.Background(), "m")
	if err != nil || calls.Load() != 1 || !strings.Contains(b.ProposalIssue, "Организатор") || b.Text != "text" || len(b.Guests) != 41 || b.Guests[0].Response != "Organizer" || b.Guests[39].Response != "Accept" || b.Guests[40].Address != "" || b.Guests[40].Response != "" {
		t.Fatalf("%v %#v", err, b)
	}
}
