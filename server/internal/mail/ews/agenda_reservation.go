package ews

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/calendar"
)

type CalendarReservation struct {
	Key, ID, Version string
	Start, End       time.Time
}

func (c *Client) ApplyCalendarReservation(ctx context.Context, desired CalendarReservation, previous calendar.ReservationState, remove bool, begin func(calendar.ReservationAttempt) error) (CalendarReservation, error) {
	found, err := c.findCalendarReservation(ctx, desired.Key)
	if err != nil {
		return CalendarReservation{}, err
	}
	if found.ID.ID == "" {
		switch {
		case remove:
			if previous.RemoteID == "" && previous.Attempt.RemoteID == "" && !previous.Attempt.Start.IsZero() {
				return CalendarReservation{}, calendar.ErrReservationPending
			}
			return desired, nil
		case previous.Attempt.Remove:
			return CalendarReservation{}, calendar.ErrReservationRemoved
		case previous.RemoteID != "" || previous.Attempt.RemoteID != "":
			return CalendarReservation{}, calendar.ErrReservationChanged
		case !previous.Attempt.Start.IsZero():
			return CalendarReservation{}, calendar.ErrReservationPending
		}
		attempt := calendar.ReservationAttempt{Start: desired.Start, End: desired.End}
		if err := begin(attempt); err != nil {
			return CalendarReservation{}, err
		}
		previous.Attempt = attempt
		if err := c.createCalendarReservation(ctx, desired); err != nil {
			return CalendarReservation{}, err
		}
		found, err = c.findCalendarReservation(ctx, desired.Key)
		if err != nil {
			return CalendarReservation{}, err
		}
	}
	if !previous.OwnsVersion(found.ID.ID, found.ID.ChangeKey, found.Start, found.End) {
		return CalendarReservation{}, calendar.ErrReservationChanged
	}
	if found.ID.ChangeKey != previous.Version && found.ID.ChangeKey != previous.Attempt.Version {
		if err := c.checkReservationContent(ctx, found.ID); err != nil {
			return CalendarReservation{}, err
		}
	}
	result := CalendarReservation{Key: desired.Key, ID: found.ID.ID, Version: found.ID.ChangeKey, Start: found.Start, End: found.End}
	if !remove && found.Start.Equal(desired.Start) && found.End.Equal(desired.End) {
		return result, nil
	}
	if remove {
		if err := begin(calendar.ReservationAttempt{RemoteID: result.ID, Version: result.Version, Start: found.Start, End: found.End, Remove: true}); err != nil {
			return CalendarReservation{}, err
		}
		return result, c.DeleteAppointment(ctx, DeleteAppointmentRequest{ID: result.ID, Version: result.Version, UID: found.UID,
			Kind: "Single", Start: found.Start, End: found.End, Organizer: found.Response == "Organizer"})
	}
	if err := begin(calendar.ReservationAttempt{RemoteID: result.ID, Version: result.Version, Start: desired.Start, End: desired.End}); err != nil {
		return CalendarReservation{}, err
	}
	if err := c.Reschedule(ctx, RescheduleRequest{ID: result.ID, Version: result.Version, UID: found.UID,
		OldStart: found.Start, OldEnd: found.End, Start: desired.Start, End: desired.End}); err != nil {
		return CalendarReservation{}, err
	}
	found, err = c.findCalendarReservation(ctx, desired.Key)
	if err != nil {
		return CalendarReservation{}, err
	}
	if found.ID.ID != result.ID || !found.Start.Equal(desired.Start) || !found.End.Equal(desired.End) {
		return CalendarReservation{}, calendar.ErrReservationChanged
	}
	result.Version, result.Start, result.End = found.ID.ChangeKey, found.Start, found.End
	return result, nil
}

// CalendarView и FindItem не отдают тело. Если подтверждаем ранее
// неизвестный ChangeKey, сверяем уже найденную запись перед его принятием.
func (c *Client) checkReservationContent(ctx context.Context, id idAttr) error {
	query := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:BodyType>Text</t:BodyType><t:AdditionalProperties>` +
		`<t:FieldURI FieldURI="item:Body"/><t:FieldURI FieldURI="item:Attachments"/><t:FieldURI FieldURI="calendar:RequiredAttendees"/><t:FieldURI FieldURI="calendar:OptionalAttendees"/>` +
		`</t:AdditionalProperties></m:ItemShape><m:ItemIds>` + itemIDsXML([]string{id.ID}) + `</m:ItemIds></m:GetItem>`
	var result envelope
	if err := c.call(ctx, query, &result); err != nil {
		return err
	}
	rows := result.Body.Resp.Messages.List
	if len(rows) != 1 || rows[0].XMLName.Local != "GetItemResponseMessage" || rows[0].Class != "Success" ||
		rows[0].Code != "NoError" || len(rows[0].Items.List) != 1 {
		return calendar.ErrReservationChanged
	}
	item := rows[0].Items.List[0]
	if item.XMLName.Local != "CalendarItem" || item.ID != id || strings.TrimSpace(item.Body.Text) != "" ||
		len(item.Attachments.Files) != 0 || len(item.Attachments.Other) != 0 || len(item.Required) != 0 || len(item.Optional) != 0 {
		return calendar.ErrReservationChanged
	}
	return nil
}

func (c *Client) findCalendarReservation(ctx context.Context, key string) (Appointment, error) {
	query := `<m:FindItem Traversal="Shallow">` + reservationShape +
		`<m:IndexedPageItemView MaxEntriesReturned="2" Offset="0" BasePoint="Beginning"/><m:Restriction><t:IsEqualTo>` +
		reservationProperty + `<t:FieldURIOrConstant><t:Constant Value="` + esc(key) +
		`"/></t:FieldURIOrConstant></t:IsEqualTo></m:Restriction><m:ParentFolderIds><t:DistinguishedFolderId Id="calendar"/></m:ParentFolderIds></m:FindItem>`
	var result envelope
	if err := c.call(ctx, query, &result); err != nil {
		return Appointment{}, err
	}
	rows := result.Body.Resp.Messages.List
	if len(rows) != 1 || rows[0].XMLName.Local != "FindItemResponseMessage" {
		return Appointment{}, fmt.Errorf("Exchange не подтвердил поиск технической записи")
	}
	if err := rows[0].err(); err != nil {
		return Appointment{}, err
	}
	folder := rows[0].RootFolder
	if rows[0].Class != "Success" || rows[0].Code != "NoError" || !isTrue(folder.Last) && folder.Last != "1" || len(folder.Appointments) > 1 {
		return Appointment{}, fmt.Errorf("Exchange вернул неполный или неоднозначный результат")
	}
	if len(folder.Appointments) == 0 {
		return Appointment{}, nil
	}
	a := folder.Appointments[0]
	if a.ReservationKey() != key || a.ID.ID == "" || a.ID.ChangeKey == "" ||
		a.Kind != "Single" || a.Meeting || a.Cancelled || a.AllDay || a.Reminder || a.FreeBusy != "Busy" ||
		a.Sensitivity != "Private" || a.Subject != calendar.ReservationTitle || a.Location != "" ||
		a.Start.IsZero() || !a.End.After(a.Start) {
		return Appointment{}, calendar.ErrReservationChanged
	}
	return a, nil
}

func (c *Client) createCalendarReservation(ctx context.Context, desired CalendarReservation) error {
	query := `<m:CreateItem SendMeetingInvitations="SendToNone"><m:SavedItemFolderId><t:DistinguishedFolderId Id="calendar"/></m:SavedItemFolderId>` +
		`<m:Items><t:CalendarItem><t:Subject>` + calendar.ReservationTitle + `</t:Subject><t:Sensitivity>Private</t:Sensitivity>` +
		`<t:ReminderIsSet>false</t:ReminderIsSet><t:ExtendedProperty>` + reservationProperty + `<t:Value>` + esc(desired.Key) +
		`</t:Value></t:ExtendedProperty><t:Start>` + desired.Start.UTC().Format(time.RFC3339) +
		`</t:Start><t:End>` + desired.End.UTC().Format(time.RFC3339) +
		`</t:End><t:LegacyFreeBusyStatus>Busy</t:LegacyFreeBusyStatus></t:CalendarItem></m:Items></m:CreateItem>`
	var result envelope
	if err := c.call(ctx, query, &result); err != nil {
		return err
	}
	rows := result.Body.Resp.Messages.List
	if len(rows) != 1 || rows[0].XMLName.Local != "CreateItemResponseMessage" || rows[0].Class != "Success" || rows[0].Code != "NoError" {
		return fmt.Errorf("Exchange не подтвердил создание технической записи")
	}
	return nil
}
