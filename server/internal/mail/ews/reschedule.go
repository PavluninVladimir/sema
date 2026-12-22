package ews

import (
	"context"
	"fmt"
	"time"
)

type RescheduleRequest struct {
	ID, Version, UID             string
	OldStart, OldEnd, Start, End time.Time
	Series, Notify               bool
}

// Read the selected item first, including its current change key. A stale
// snapshot or a meeting owned by somebody else must never produce an update.
func (c *Client) Reschedule(ctx context.Context, q RescheduleRequest) error {
	if q.ID == "" || q.Version == "" || q.OldStart.IsZero() || q.Start.IsZero() || !q.End.After(q.Start) {
		return fmt.Errorf("проверьте время встречи")
	}
	get := func(ref string) (rawItem, error) {
		var env envelope
		if err := c.call(ctx, "<m:GetItem>"+appointmentShape+"<m:ItemIds>"+ref+"</m:ItemIds></m:GetItem>", &env); err != nil {
			return rawItem{}, err
		}
		rr := env.Body.Resp.Messages.List
		if len(rr) != 1 || rr[0].XMLName.Local != "GetItemResponseMessage" || rr[0].Class != "Success" || len(rr[0].Items.List) != 1 {
			return rawItem{}, fmt.Errorf("Exchange не подтвердил встречу. Обновите календарь")
		}
		r := rr[0].Items.List[0]
		if r.XMLName.Local != "CalendarItem" || r.ID.ID == "" || r.ID.ChangeKey == "" || r.CalendarCancelled || r.CalendarResponse != "Organizer" || q.Notify != r.CalendarMeeting || r.CalendarUID != q.UID {
			return rawItem{}, fmt.Errorf("встреча изменилась или нет прав организатора")
		}
		return r, nil
	}
	r, err := get(`<t:ItemId Id="` + esc(q.ID) + `"/>`)
	if err != nil {
		return err
	}
	if r.ID.ID != q.ID || r.ID.ChangeKey != q.Version || !r.CalendarStart.Equal(q.OldStart) || !r.CalendarEnd.Equal(q.OldEnd) || r.CalendarKind == "RecurringMaster" {
		return fmt.Errorf("встреча уже изменилась. Обновите календарь")
	}
	if q.Series {
		if r.CalendarKind != "Occurrence" || q.UID == "" || q.Start.In(time.Local).Format(time.DateOnly) != q.OldStart.In(time.Local).Format(time.DateOnly) {
			return fmt.Errorf("для всей серии можно изменить часы обычного повторения в том же дне")
		}
		r, err = get(`<t:RecurringMasterItemId OccurrenceId="` + esc(q.ID) + `"/>`)
		if err != nil {
			return err
		}
		if r.CalendarKind != "RecurringMaster" || r.CalendarStart.IsZero() || r.CalendarEnd.Sub(r.CalendarStart) != q.OldEnd.Sub(q.OldStart) {
			return fmt.Errorf("не удалось подтвердить расписание серии")
		}
		q.Start = r.CalendarStart.Add(q.Start.Sub(q.OldStart))
		q.End = r.CalendarEnd.Add(q.End.Sub(q.OldEnd))
	}
	send := "SendToNone"
	if q.Notify {
		send = "SendToAllAndSaveCopy"
	}
	set := func(name string, v time.Time) string {
		return `<t:SetItemField><t:FieldURI FieldURI="calendar:` + name + `"/><t:CalendarItem><t:` + name + `>` + v.UTC().Format(time.RFC3339) + `</t:` + name + `></t:CalendarItem></t:SetItemField>`
	}
	body := `<m:UpdateItem ConflictResolution="NeverOverwrite" SendMeetingInvitationsOrCancellations="` + send + `"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + esc(r.ID.ID) + `" ChangeKey="` + esc(r.ID.ChangeKey) + `"/><t:Updates>` + set("Start", q.Start) + set("End", q.End) + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
	var env envelope
	if err := c.call(ctx, body, &env); err != nil {
		return err
	}
	rr := env.Body.Resp.Messages.List
	if len(rr) != 1 || rr[0].XMLName.Local != "UpdateItemResponseMessage" || rr[0].Class != "Success" || rr[0].Code != "NoError" {
		return fmt.Errorf("Exchange не подтвердил изменение. Обновите календарь")
	}
	return nil
}
