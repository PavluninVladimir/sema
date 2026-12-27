package api

import (
	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/PavluninVladimir/sema/server/internal/mail/ews"
	"testing"
)

func TestMeetingRoster(t *testing.T) {
	guests := []ews.MeetingGuest{{Name: "Имя", Response: "Organizer"}, {Address: "me@example.org"}, {Address: "Me@example.org"}, {Name: "Гость"}}
	r := meetingRoster(guests, "ME@example.org", calendar.Event{InviteStatus: "Tentative"})
	if len(r) != 3 || r[0].Tint != "Organizer" || r[1].Role != "self" || r[1].Tint != "Tentative" || r[2].Tint != "" {
		t.Fatal(r)
	}
}
