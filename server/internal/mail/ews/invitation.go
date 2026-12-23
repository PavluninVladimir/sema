package ews

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type InvitationReply struct {
	ProposedStart, ProposedEnd         time.Time
	ID, Version, UID, Previous, Answer string
	Start, End                         time.Time
	Series                             bool
}

// Reply to the item whose change key the user saw. Never retry CreateItem:
// when the response is lost, the organizer may already have the reply.
func (c *Client) ReplyInvitation(ctx context.Context, q InvitationReply) error {
	tag := map[string]string{"Accept": "AcceptItem", "Tentative": "TentativelyAcceptItem", "Decline": "DeclineItem"}[q.Answer]
	proposing := !q.ProposedStart.IsZero() || !q.ProposedEnd.IsZero()
	if proposing && (q.Series || q.Answer == "Accept" || q.ProposedStart.IsZero() || !q.ProposedStart.Before(q.ProposedEnd) || q.ProposedStart.Equal(q.Start) && q.ProposedEnd.Equal(q.End)) {
		return fmt.Errorf("проверьте предложенное время")
	}
	if tag == "" || q.ID == "" || q.Version == "" || !proposing && q.Previous == q.Answer || q.Previous != "NoResponseReceived" && q.Previous != "Accept" && q.Previous != "Tentative" {
		return fmt.Errorf("ответ на эту встречу недоступен")
	}
	changed := fmt.Errorf("приглашение изменилось. Ответ не отправлен. Обновите календарь")
	shape := appointmentShape
	if proposing {
		shape = strings.Replace(shape, "</t:AdditionalProperties>", "<t:FieldURI FieldURI=\"item:ResponseObjects\"/></t:AdditionalProperties>", 1)
	}
	get := func(ref string) (rawItem, error) {
		var env envelope
		if err := c.call(ctx, "<m:GetItem>"+shape+"<m:ItemIds>"+ref+"</m:ItemIds></m:GetItem>", &env); err != nil {
			return rawItem{}, err
		}
		rows := env.Body.Resp.Messages.List
		if len(rows) != 1 || rows[0].XMLName.Local != "GetItemResponseMessage" || rows[0].Class != "Success" || len(rows[0].Items.List) != 1 {
			return rawItem{}, changed
		}
		r := rows[0].Items.List[0]
		if r.XMLName.Local != "CalendarItem" || !r.CalendarMeeting || r.CalendarCancelled || r.CalendarUID != q.UID || r.CalendarResponse != q.Previous || r.ID.ID == "" || r.ID.ChangeKey == "" {
			return rawItem{}, changed
		}
		return r, nil
	}
	r, err := get(`<t:ItemId Id="` + esc(q.ID) + `"/>`)
	if err != nil {
		return err
	}
	if r.ID.ID != q.ID || r.ID.ChangeKey != q.Version || r.CalendarKind == "RecurringMaster" || !q.Start.IsZero() && (!r.CalendarStart.Equal(q.Start) || !r.CalendarEnd.Equal(q.End)) {
		return changed
	}
	if q.Series {
		if r.CalendarKind != "Occurrence" || q.UID == "" {
			return changed
		}
		r, err = get(`<t:RecurringMasterItemId OccurrenceId="` + esc(q.ID) + `"/>`)
		if err != nil {
			return err
		}
		if r.CalendarKind != "RecurringMaster" {
			return changed
		}
	}
	var proposal string
	if proposing {
		if r.ProposeNewTime == nil {
			return fmt.Errorf("организатор не разрешил предложить другое время. Ответ не отправлен")
		}
		proposal = "<t:ProposedStart>" + q.ProposedStart.UTC().Format(time.RFC3339) + "</t:ProposedStart><t:ProposedEnd>" + q.ProposedEnd.UTC().Format(time.RFC3339) + "</t:ProposedEnd>"
	}
	body := `<m:CreateItem MessageDisposition="SendAndSaveCopy"><m:Items><t:` + tag + `><t:ReferenceItemId Id="` + esc(r.ID.ID) + `" ChangeKey="` + esc(r.ID.ChangeKey) + `"/>` + proposal + `</t:` + tag + `></m:Items></m:CreateItem>`
	var env envelope
	if err := c.call(ctx, body, &env); err == nil {
		rr := env.Body.Resp.Messages.List
		if len(rr) == 1 && rr[0].XMLName.Local == "CreateItemResponseMessage" {
			if rr[0].Class == "Success" && rr[0].Code == "NoError" {
				return nil
			}
			if rr[0].Class == "Error" {
				return fmt.Errorf("Exchange отклонил ответ. Обновите календарь")
			}
		}
	}
	return fmt.Errorf("Exchange не подтвердил ответ. Проверьте календарь перед повторной отправкой")
}
