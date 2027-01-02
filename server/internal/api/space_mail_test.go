package api

import (
	"context"
	"testing"
)

func TestSpaceMailOwnerOnly(t *testing.T) {
	s, st := testServer(t)
	st.SetSourceDesk(true)
	for _, tab := range []string{spaceMail, spacePending} {
		d, err := s.buildScreenForPhone(tab, "", "", 0, false, false, deskLayout)
		if err != nil || d.Heading != "Получение почты" || len(d.Components) == 0 {
			t.Fatalf("mail screen %s %v %v", tab, err, d.Heading)
		}
		for _, c := range d.Components {
			if c.ID == "agenda-timing" || c.ID == "federation-switch" {
				t.Fatal("unrelated controls")
			}
		}
	}
	if err := s.spaceMailPage(&Document{guest: true, deskLive: true, modelControlLive: true}, false); err == nil {
		t.Fatal("guest")
	}
	req := actionRequest{ctx: context.Background(), Action: "profile_mail_gmail", Screen: spaceMail, owner: true, desk: true}
	if _, err := s.sourceRouteActions(req); err == nil {
		t.Fatal("unconfirmed")
	}
	req.Params = map[string]string{"confirmed": "true"}
	req.Target = "someone/stale/проба"
	if _, err := s.sourceRouteActions(req); err == nil {
		t.Fatal("stale")
	}
}
