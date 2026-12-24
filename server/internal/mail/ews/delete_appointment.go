package ews

import (
	"context"
	"fmt"
	"time"
)

// DeleteAppointment удаляет ровно один элемент календаря. Для гостя
// SendToNone не создаёт ни отказа, ни отмены для других участников.
type DeleteAppointmentRequest struct {
	ID, Version, UID, Kind, Response string
	Start, End                       time.Time
	Meeting, Organizer, AllDay       bool
}

func (c *Client) DeleteAppointment(ctx context.Context, q DeleteAppointmentRequest) error {
	changed := fmt.Errorf("Событие изменилось. Обновите календарь перед удалением")
	if q.ID == "" || q.Version == "" || (q.Kind != "Single" && q.Kind != "Occurrence" && q.Kind != "Exception") {
		return changed
	}
	var read envelope
	if err := c.call(ctx, "<m:GetItem>"+appointmentShape+"<m:ItemIds>"+itemIDsXML([]string{q.ID})+"</m:ItemIds></m:GetItem>", &read); err != nil {
		return err
	}
	rows := read.Body.Resp.Messages.List
	if len(rows) != 1 || rows[0].XMLName.Local != "GetItemResponseMessage" || rows[0].Class != "Success" || rows[0].Code != "NoError" || len(rows[0].Items.List) != 1 {
		return changed
	}
	r := rows[0].Items.List[0]
	if r.XMLName.Local != "CalendarItem" || r.ID.ID != q.ID || r.ID.ChangeKey != q.Version ||
		r.CalendarUID != q.UID || r.CalendarKind != q.Kind || r.CalendarCancelled || r.CalendarMeeting != q.Meeting ||
		r.CalendarAllDay != q.AllDay || (!q.AllDay && (!r.CalendarStart.Equal(q.Start) || !r.CalendarEnd.Equal(q.End))) ||
		(r.CalendarResponse == "Organizer") != q.Organizer {
		return changed
	}
	send := "SendToNone"
	if q.Meeting {
		if q.Organizer {
			send = "SendToAllAndSaveCopy"
		} else if r.CalendarResponse != q.Response || (q.Response != "Accept" && q.Response != "Tentative" && q.Response != "NoResponseReceived" && q.Response != "Decline") {
			return changed
		}
	}
	body := `<m:DeleteItem DeleteType="MoveToDeletedItems" SendMeetingCancellations="` + send + `"><m:ItemIds><t:ItemId Id="` + esc(q.ID) + `" ChangeKey="` + esc(q.Version) + `"/></m:ItemIds></m:DeleteItem>`
	var write envelope
	// Ответ мог потеряться после удаления. Запрос не повторяем.
	if err := c.call(ctx, body, &write); err == nil {
		result := write.Body.Resp.Messages.List
		if len(result) == 1 && result[0].XMLName.Local == "DeleteItemResponseMessage" {
			if result[0].Class == "Success" && result[0].Code == "NoError" {
				return nil
			}
			if result[0].Class == "Error" {
				return fmt.Errorf("Exchange отклонил удаление. Обновите календарь")
			}
		}
	}
	return fmt.Errorf("Exchange не подтвердил удаление. Проверьте календарь перед повтором")
}
