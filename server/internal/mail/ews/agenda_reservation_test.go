package ews

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
	"github.com/google/uuid"
)

type agendaRoundTrip func(*http.Request) (*http.Response, error)

func (f agendaRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExchangeAgendaReservationChecksBeforeRetry(t *testing.T) {
	stamp := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	key := uuid.NewString()
	desired := CalendarReservation{Key: key, Start: stamp, End: stamp.Add(time.Hour)}
	creates, deletes, updates := 0, 0, 0
	remote := CalendarReservation{}
	manualBody := ""
	c, err := NewClient(Config{URL: "https://example.org/EWS/Exchange.asmx", Auth: AuthBasic, Login: "fixture@example.org", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	answer := func(action, content string) string {
		response := action + "Response"
		message := response + "Message"
		return `<Envelope><Body><` + response + `><ResponseMessages><` + message +
			` ResponseClass="Success"><ResponseCode>NoError</ResponseCode>` + content +
			`</` + message + `></ResponseMessages></` + response + `></Body></Envelope>`
	}
	c.http.Transport = agendaRoundTrip(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		xml := string(body)
		item := ""
		if remote.ID != "" {
			item = fmt.Sprintf(`<CalendarItem><ItemId Id="%s" ChangeKey="%s"/><Subject>Занято</Subject><Sensitivity>Private</Sensitivity>%s<CalendarItemType>Single</CalendarItemType><MyResponseType>Organizer</MyResponseType><LegacyFreeBusyStatus>Busy</LegacyFreeBusyStatus><Start>%s</Start><End>%s</End><ExtendedProperty>%s<Value>%s</Value></ExtendedProperty></CalendarItem>`,
				remote.ID, remote.Version, manualBody, remote.Start.Format(time.RFC3339), remote.End.Format(time.RFC3339), reservationProperty, key)
		}
		var payload string
		switch {
		case strings.Contains(xml, "<m:FindItem"):
			if !strings.Contains(xml, `<t:Constant Value="`+key+`"/>`) {
				t.Fatal("поиск без случайного ключа")
			}
			payload = answer("FindItem", `<RootFolder IncludesLastItemInRange="true"><Items>`+item+`</Items></RootFolder>`)
		case strings.Contains(xml, "<m:CreateItem"):
			creates++
			if !strings.Contains(xml, `SendMeetingInvitations="SendToNone"`) || !strings.Contains(xml, "<t:ReminderIsSet>false") ||
				!strings.Contains(xml, "<t:LegacyFreeBusyStatus>Busy") || strings.Contains(xml, "Attendee") ||
				strings.Contains(xml, "<t:Body>") || strings.Contains(xml, "<t:Location>") {
				t.Fatal("создание не ограничено технической записью")
			}
			return nil, io.ErrUnexpectedEOF
		case strings.Contains(xml, "<m:GetItem"):
			payload = answer("GetItem", "<Items>"+item+"</Items>")
		case strings.Contains(xml, "<m:UpdateItem"):
			updates++
			if !strings.Contains(xml, `ConflictResolution="NeverOverwrite"`) || !strings.Contains(xml, `ChangeKey="`+remote.Version+`"`) ||
				!strings.Contains(xml, `SendMeetingInvitationsOrCancellations="SendToNone"`) {
				t.Fatal("обновление без проверки версии или с уведомлением")
			}
			remote.Start, remote.End, remote.Version = desired.Start, desired.End, fmt.Sprintf("v%d", updates+1)
			return nil, io.ErrUnexpectedEOF
		case strings.Contains(xml, "<m:DeleteItem"):
			deletes++
			if !strings.Contains(xml, `ChangeKey="`+remote.Version+`"`) || !strings.Contains(xml, `SendMeetingCancellations="SendToNone"`) {
				t.Fatal("удаление без проверки версии или с уведомлением")
			}
			remote = CalendarReservation{}
			return nil, io.ErrUnexpectedEOF
		default:
			t.Fatal("неожиданный SOAP-вызов")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	state := calendar.ReservationState{}
	apply := func(remove bool) (CalendarReservation, error) {
		return c.ApplyCalendarReservation(t.Context(), desired, state, remove, func(attempt calendar.ReservationAttempt) error {
			state.Attempt = attempt
			return nil
		})
	}
	if _, err := apply(false); err == nil {
		t.Fatal("потерянный ответ принят")
	}
	if _, err := apply(false); !errors.Is(err, calendar.ErrReservationPending) || creates != 1 {
		t.Fatal(creates, err)
	}
	remote = CalendarReservation{Key: key, ID: "reserved", Version: "v1", Start: desired.Start, End: desired.End}
	desired.Start, desired.End = desired.Start.Add(time.Hour), desired.End.Add(time.Hour)
	if _, err := apply(false); err == nil || updates != 1 {
		t.Fatal(updates, err)
	}
	desired.Start, desired.End = desired.Start.Add(time.Hour), desired.End.Add(time.Hour)
	if _, err := apply(false); err == nil || updates != 2 {
		t.Fatal(updates, err)
	}
	manualBody = "<Body>Ручная правка</Body>"
	remote.Version = "manual"
	if _, err := apply(true); !errors.Is(err, calendar.ErrReservationChanged) || deletes != 0 {
		t.Fatal(deletes, err)
	}
	manualBody = ""
	remote.Version = "v3"
	updated, err := apply(false)
	if err != nil || updated.Version != "v3" || !updated.Start.Equal(desired.Start) || updates != 2 {
		t.Fatal(updated, updates, err)
	}
	if _, err := apply(true); err == nil || deletes != 1 {
		t.Fatal(deletes, err)
	}
	if _, err := apply(true); err != nil || deletes != 1 {
		t.Fatal(deletes, err)
	}
	if _, err := apply(false); !errors.Is(err, calendar.ErrReservationRemoved) || creates != 1 {
		t.Fatal(creates, err)
	}
}
