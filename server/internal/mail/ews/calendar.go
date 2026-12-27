package ews

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Appointment — один экземпляр встречи. CalendarView раскрывает серии на стороне Exchange.
type Appointment struct {
	Extended         []appointmentExtendedProperty `xml:"ExtendedProperty"`
	FreeBusy         string                        `xml:"LegacyFreeBusyStatus"`
	Sensitivity      string                        `xml:"Sensitivity"`
	Reminder         bool                          `xml:"ReminderIsSet"`
	Organizer        string                        `xml:"Organizer>Mailbox>Name"`
	OrganizerAddress string                        `xml:"Organizer>Mailbox>EmailAddress"`
	ID               idAttr                        `xml:"ItemId"`
	Subject          string                        `xml:"Subject"`
	Location         string                        `xml:"Location"`
	Start            time.Time                     `xml:"Start"`
	End              time.Time                     `xml:"End"`
	AllDay           bool                          `xml:"IsAllDayEvent"`
	Cancelled        bool                          `xml:"IsCancelled"`
	Kind             string                        `xml:"CalendarItemType"`
	Response         string                        `xml:"MyResponseType"`
	UID              string                        `xml:"UID"`
	Meeting          bool                          `xml:"IsMeeting"`
}

type appointmentExtendedProperty struct {
	Field struct {
		Set  string `xml:"DistinguishedPropertySetId,attr"`
		GUID string `xml:"PropertySetId,attr"`
		Name string `xml:"PropertyName,attr"`
		Type string `xml:"PropertyType,attr"`
	} `xml:"ExtendedFieldURI"`
	Value string `xml:"Value"`
}

const reservationProperty = `<t:ExtendedFieldURI DistinguishedPropertySetId="PublicStrings" PropertyName="SemaAgendaReservation" PropertyType="String"/>`

func (a Appointment) ReservationKey() string {
	for _, p := range a.Extended {
		public := p.Field.Set == "PublicStrings" ||
			strings.EqualFold(strings.Trim(p.Field.GUID, "{}"), "00020329-0000-0000-c000-000000000046")
		if public && p.Field.Name == "SemaAgendaReservation" && p.Field.Type == "String" {
			return p.Value
		}
	}
	return ""
}

const appointmentProperties = `<m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>` +
	`<t:FieldURI FieldURI="item:Subject"/><t:FieldURI FieldURI="calendar:Start"/><t:FieldURI FieldURI="calendar:End"/>` +
	`<t:FieldURI FieldURI="calendar:Location"/><t:FieldURI FieldURI="calendar:IsAllDayEvent"/><t:FieldURI FieldURI="calendar:IsCancelled"/>` +
	`<t:FieldURI FieldURI="calendar:CalendarItemType"/><t:FieldURI FieldURI="calendar:MyResponseType"/><t:FieldURI FieldURI="calendar:IsMeeting"/><t:FieldURI FieldURI="calendar:Organizer"/><t:FieldURI FieldURI="calendar:UID"/>`
const appointmentShape = appointmentProperties + `</t:AdditionalProperties></m:ItemShape>`
const reservationShape = appointmentProperties +
	`<t:FieldURI FieldURI="calendar:LegacyFreeBusyStatus"/><t:FieldURI FieldURI="item:Sensitivity"/><t:FieldURI FieldURI="item:ReminderIsSet"/>` +
	reservationProperty + `</t:AdditionalProperties></m:ItemShape>`

func (c *Client) Appointments(ctx context.Context, from, to time.Time) ([]Appointment, error) {
	return c.calendarItems(ctx, from, to, false)
}

// CalendarUpdates includes explicit cancellation notices. Absence of a meeting
// from a CalendarView is not evidence that the organizer has cancelled it.
func (c *Client) CalendarUpdates(ctx context.Context, from, to time.Time) ([]Appointment, error) {
	return c.calendarItems(ctx, from, to, true)
}

func (c *Client) calendarItems(ctx context.Context, from, to time.Time, includeCancelled bool) ([]Appointment, error) {
	if !from.Before(to) || to.After(from.AddDate(1, 0, 0)) {
		return nil, fmt.Errorf("проверьте границы календаря")
	}
	seen := map[string]bool{}
	var out []Appointment
	// CalendarView не имеет смещения. При ограничении ответа делим период,
	// сохраняя пересекающие границу встречи один раз. Не выдаём неполный ответ за полный.
	var read func(time.Time, time.Time) error
	budget := 64
	read = func(a, b time.Time) error {
		budget--
		if budget < 0 {
			return fmt.Errorf("слишком много встреч, выберите меньший период")
		}
		body := `<m:FindItem Traversal="Shallow">` + reservationShape +
			`<m:CalendarView MaxEntriesReturned="500" StartDate="` + a.UTC().Format(time.RFC3339) + `" EndDate="` + b.UTC().Format(time.RFC3339) + `"/>` +
			`<m:ParentFolderIds><t:DistinguishedFolderId Id="calendar"/></m:ParentFolderIds></m:FindItem>`
		var env envelope
		if err := c.call(ctx, body, &env); err != nil {
			return err
		}
		rows := env.Body.Resp.Messages.List
		if len(rows) != 1 || rows[0].XMLName.Local != "FindItemResponseMessage" {
			return fmt.Errorf("Exchange не прислал календарь")
		}
		m := rows[0]
		if err := m.err(); err != nil {
			return err
		}
		if m.Class != "Success" || m.RootFolder.Last == "" {
			return fmt.Errorf("неполный ответ календаря Exchange")
		}
		if !isTrue(m.RootFolder.Last) && m.RootFolder.Last != "1" {
			if b.Sub(a) <= time.Minute {
				return fmt.Errorf("слишком много встреч за минуту")
			}
			mid := a.Add(b.Sub(a) / 2).Truncate(time.Second)
			if err := read(a, mid); err != nil {
				return err
			}
			return read(mid, b)
		}
		for _, item := range m.RootFolder.Appointments {
			if item.Cancelled && (!includeCancelled || !item.Meeting || item.ID.ID == "" || item.Start.IsZero() || item.End.Before(item.Start)) {
				continue
			}
			if item.ID.ID == "" || item.Start.IsZero() || item.End.Before(item.Start) {
				return fmt.Errorf("Exchange вернул встречу без времени или идентификатора")
			}
			if !item.Start.Before(to) || !item.End.After(from) {
				continue
			}
			key := item.ID.ID + "\x00" + item.Start.UTC().Format(time.RFC3339Nano)
			if !seen[key] {
				seen[key] = true
				out = append(out, item)
			}
		}
		return nil
	}
	if err := read(from, to); err != nil {
		return nil, err
	}
	return out, nil
}
