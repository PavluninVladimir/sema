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

func TestInvitationReply(t *testing.T) {
	for _, test := range []struct {
		name, answer, tag                     string
		proposal, permit, stale, lost, series bool
		writes                                int
	}{
		{"accept", "Accept", "AcceptItem", false, false, false, false, false, 1},
		{"series", "Accept", "AcceptItem", false, false, false, false, true, 1},
		{"tentative", "Tentative", "TentativelyAcceptItem", true, true, false, false, false, 1},
		{"decline", "Decline", "DeclineItem", true, true, false, false, false, 1},
		{"unavailable", "Decline", "", true, false, false, false, false, 0},
		{"lost-proposal", "Decline", "DeclineItem", true, true, false, true, false, 1},
		{"forbidden", "Decline", "", true, false, false, false, false, 0},
		{"moved", "Decline", "", false, false, true, false, false, 0},
		{"unconfirmed", "Decline", "DeclineItem", false, false, false, true, false, 1},
		{"whole-series-proposal", "Tentative", "", true, true, false, false, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				q := string(b)
				if strings.Contains(q, `Version="Exchange2013_SP1"`) != test.proposal {
					t.Error("unexpected EWS schema")
				}
				fmt.Fprint(w, "<Envelope><Body>")
				if strings.Contains(q, "<m:GetItem>") {
					id, version, kind := "selected", "v1", "Occurrence"
					if test.stale {
						version = "moved"
					}
					if strings.Contains(q, "RecurringMasterItemId") {
						id, version, kind = "master", "v2", "RecurringMaster"
					}
					resp := ""
					if test.permit {
						resp = "<ResponseObjects><ProposeNewTime/></ResponseObjects>"
					}
					if test.name == "forbidden" {
						resp = "<AllowNewTimeProposal>false</AllowNewTimeProposal><ResponseObjects><ProposeNewTime/></ResponseObjects>"
					}
					if test.proposal && (!strings.Contains(q, "item:ResponseObjects") || !strings.Contains(q, "calendar:AllowNewTimeProposal")) {
						t.Error("permissions not requested")
					}
					fmt.Fprintf(w, `<GetItemResponse><ResponseMessages><GetItemResponseMessage ResponseClass="Success"><ResponseCode>NoError</ResponseCode><Items><CalendarItem><ItemId Id="%s" ChangeKey="%s"/><Start>2026-12-22T09:00:00Z</Start><End>2026-12-22T10:00:00Z</End><MyResponseType>%s</MyResponseType><IsMeeting>true</IsMeeting><UID>abc</UID><CalendarItemType>%s</CalendarItemType>%s</CalendarItem></Items></GetItemResponseMessage></ResponseMessages></GetItemResponse>`, id, version, "NoResponseReceived", kind, resp)
				} else if strings.Contains(q, "<m:CreateItem ") {
					writes.Add(1)
					if !strings.Contains(q, "<t:"+test.tag+">") || !strings.Contains(q, "SendAndSaveCopy") || !strings.Contains(q, "ReferenceItemId") || strings.Contains(q, "master") != test.series {
						t.Error("bad response type or scope")
					}
					if strings.Contains(q, "<t:ProposedStart>2026-12-22T11:00:00Z</t:ProposedStart><t:ProposedEnd>2026-12-22T12:00:00Z</t:ProposedEnd>") != test.proposal {
						t.Error("bad time proposal")
					}
					if test.lost {
						return
					}
					fmt.Fprint(w, "<CreateItemResponse><ResponseMessages><CreateItemResponseMessage ResponseClass=\"Success\"><ResponseCode>NoError</ResponseCode></CreateItemResponseMessage></ResponseMessages></CreateItemResponse>")
				} else {
					t.Error("unexpected operation")
				}
				fmt.Fprint(w, "</Body></Envelope>")
			}))
			defer srv.Close()
			c, err := NewClient(Config{URL: srv.URL + "/EWS/Exchange.asmx", Auth: AuthBasic, Login: "office@example.org", Password: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			st := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
			req := InvitationReply{ID: "selected", UID: "abc", Version: "v1", Previous: "NoResponseReceived", Answer: test.answer, Start: st, End: st.Add(time.Hour), Series: test.series}
			if test.proposal {
				req.ProposedStart = st.Add(2 * time.Hour)
				req.ProposedEnd = st.Add(3 * time.Hour)
			}
			err = c.ReplyInvitation(context.Background(), req)
			if c.cfg.Version != DefaultVersion {
				t.Error("changed shared client")
			}
			if test.proposal && !test.permit && (err == nil || strings.Contains(err.Error(), "Организатор") != (test.name == "forbidden")) {
				t.Errorf("wrong reason: %v", err)
			}
			if int(writes.Load()) != test.writes || (err == nil) != (test.writes == 1 && !test.lost) {
				t.Fatal(err, writes.Load())
			}
		})
	}
}
