package ews

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
)

type MeetingGuest struct {
	Name, Address, Response string
}

// The roster is fetched with a calendar item only. Files are opt-in.
type DeskBody struct {
	ProposalIssue string         `xml:"-" json:"-"`
	Guests        []MeetingGuest `xml:"-" json:"-"`
	Type          string         `xml:"BodyType,attr"`
	Text          string         `xml:",chardata"`
}
type DeskFile struct {
	ID       idAttr `xml:"AttachmentId"`
	Name     string `xml:"Name"`
	Type     string `xml:"ContentType"`
	CID      string `xml:"ContentId"`
	Location string `xml:"ContentLocation"`
	Size     int64  `xml:"Size"`
	Inline   bool   `xml:"IsInline"`
	Data     string `xml:"Content"`
}
type deskAttachments struct {
	Files []DeskFile `xml:"FileAttachment"`
	Other []struct{} `xml:"ItemAttachment"`
}

func (c *Client) DeskRead(ctx context.Context, id string) (DeskBody, []DeskFile, error) {
	return c.deskReadItem(ctx, id, false)
}
func (c *Client) DeskAppointment(ctx context.Context, id string) (DeskBody, []DeskFile, error) {
	return c.deskReadItem(ctx, id, true)
}
func (c *Client) deskReadItem(ctx context.Context, id string, appointment bool) (DeskBody, []DeskFile, error) {
	var env envelope
	extra := ""
	if appointment {
		extra = proposalFields + `<t:FieldURI FieldURI="calendar:Organizer"/><t:FieldURI FieldURI="calendar:RequiredAttendees"/><t:FieldURI FieldURI="calendar:OptionalAttendees"/>`
	}
	q := `<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:BodyType>Best</t:BodyType><t:AdditionalProperties><t:FieldURI FieldURI="item:Body"/><t:FieldURI FieldURI="item:Attachments"/>` + extra + `</t:AdditionalProperties></m:ItemShape><m:ItemIds>` + itemIDsXML([]string{id}) + `</m:ItemIds></m:GetItem>`
	reader := c
	if appointment {
		reader = c.proposalClient()
	}
	err := reader.call(ctx, q, &env)
	if appointment && (IsCode(err, "ErrorInvalidServerVersion") || IsCode(err, "ErrorInvalidSchemaVersionForMailboxVersion")) {
		// Только чтение описания на старом сервере. Отправка не повторяется.
		env = envelope{}
		err = c.call(ctx, strings.Replace(q, proposalFields, "", 1), &env)
	}
	if err != nil {
		return DeskBody{}, nil, err
	}
	for _, m := range env.Body.Resp.Messages.List {
		if err := m.err(); err != nil {
			return DeskBody{}, nil, err
		}
		for _, it := range m.Items.List {
			if appointment && it.ID.ID == id && it.XMLName.Local == "CalendarItem" {
				it.Body.ProposalIssue = it.proposalIssue()
				it.Organizer.Response = "Organizer"
				for _, list := range [][]mailboxList{{it.Organizer}, it.Required, it.Optional} {
					for _, guest := range list {
						for _, a := range guest.List {
							addr := strings.TrimSpace(a.Email)
							if (a.Routing != "" && a.Routing != "SMTP") || !SMTPAddress(addr) {
								addr = ""
							}
							it.Body.Guests = append(it.Body.Guests, MeetingGuest{strings.TrimSpace(a.Name), addr, guest.Response})
						}
					}
				}
				return it.Body, it.Attachments.Files, nil
			}
			if !appointment && it.ID.ID == id && len(it.Attachments.Other) == 0 {
				// A calendar-only reply can have an empty EWS Body. Let the
				// caller read its MIME representation through the usual gateway.
				if it.XMLName.Local == "MeetingResponse" && strings.TrimSpace(it.Body.Text) == "" && len(it.Attachments.Files) == 0 {
					return DeskBody{}, nil, nil
				}
				return it.Body, it.Attachments.Files, nil
			}
		}
	}
	if appointment {
		return DeskBody{}, nil, fmt.Errorf("Exchange не вернул данные встречи")
	}
	return DeskBody{}, nil, nil
}
func (c *Client) DeskFiles(ctx context.Context, ids []string, budget int) (map[string][]byte, error) {
	wanted := map[string]bool{}
	var q strings.Builder
	q.WriteString(`<m:GetAttachment><m:AttachmentIds>`)
	for _, id := range ids {
		if id != "" && !wanted[id] {
			wanted[id] = true
			q.WriteString(`<t:AttachmentId Id="` + esc(id) + `"/>`)
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	q.WriteString(`</m:AttachmentIds></m:GetAttachment>`)
	var env envelope
	if err := c.call(ctx, q.String(), &env); err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	var failure error
	for _, msg := range env.Body.Resp.Messages.List {
		if err := msg.err(); err != nil {
			failure = err
			continue
		}
		for _, f := range msg.Attachments.Files {
			if !wanted[f.ID.ID] {
				continue
			}
			encoded := strings.Join(strings.Fields(f.Data), "")
			if len(encoded) > base64.StdEncoding.EncodedLen(budget) {
				failure = fmt.Errorf("вложение слишком большое")
				continue
			}
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil || len(data) > budget {
				failure = fmt.Errorf("не удалось прочитать вложение")
				continue
			}
			budget -= len(data)
			out[f.ID.ID] = data
		}
	}
	// A broken inline attachment must not discard valid siblings.
	if len(out) == 0 {
		return nil, failure
	}
	return out, nil
}
