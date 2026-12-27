package ews

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// WatchInbox использует исходящее соединение, без публичного адреса для
// обратных вызовов. Уведомления лишь инвалидируют локальное представление.
func (c *Client) WatchInbox(ctx context.Context, ready, changed func()) error {
	var response envelope
	err := c.call(ctx, `<m:Subscribe><m:StreamingSubscriptionRequest><t:FolderIds><t:DistinguishedFolderId Id="inbox"/></t:FolderIds><t:EventTypes><t:EventType>NewMailEvent</t:EventType><t:EventType>CreatedEvent</t:EventType><t:EventType>DeletedEvent</t:EventType><t:EventType>MovedEvent</t:EventType><t:EventType>ModifiedEvent</t:EventType></t:EventTypes></m:StreamingSubscriptionRequest></m:Subscribe>`, &response)
	if err != nil {
		return err
	}
	msgs := response.Body.Resp.Messages.List
	if len(msgs) != 1 {
		return errors.New("Exchange не подтвердил подписку")
	}
	if err := msgs[0].err(); err != nil {
		return err
	}
	if msgs[0].SubscriptionID == "" {
		return errors.New("нет подписки Exchange")
	}
	id := "<m:SubscriptionId>" + esc(msgs[0].SubscriptionID) + "</m:SubscriptionId>"
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = c.call(end, "<m:Unsubscribe>"+id+"</m:Unsubscribe>", &envelope{})
		c.http.CloseIdleConnections()
	}()
	stream := *c
	client := *c.http
	client.Timeout = 90 * time.Second
	stream.http = &client
	body := "<m:GetStreamingEvents><m:SubscriptionIds>" + id + "</m:SubscriptionIds><m:ConnectionTimeout>1</m:ConnectionTimeout></m:GetStreamingEvents>"
	active := false
	for ctx.Err() == nil {
		start := time.Now()
		resp, err := stream.post(ctx, body)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("Exchange HTTP %d", resp.StatusCode)
		}
		err = readChanges(resp.Body, func() {
			if !active {
				active = true
				ready()
			}
		}, changed)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if time.Since(start) < time.Second {
			return errors.New("Exchange закрыл поток")
		}
	}
	return ctx.Err()
}

// На одном соединении бывает несколько SOAP-конвертов. Отдаём событие
// сразу при получении, не дожидаясь завершения минутного запроса.
func readChanges(in io.Reader, ready, changed func()) error {
	dec := xml.NewDecoder(io.LimitReader(in, 8<<20))
	for {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		if tag, ok := token.(xml.StartElement); ok {
			switch tag.Name.Local {
			case "Fault":
				return errors.New("ошибка подписки Exchange")
			case "ResponseCode", "ConnectionStatus":
				var v string
				if err := dec.DecodeElement(&v, &tag); err != nil {
					return err
				}
				if tag.Name.Local == "ConnectionStatus" {
					if v == "Closed" {
						return nil
					}
					if v == "OK" {
						ready()
					}
				} else if v != "NoError" {
					return &ResponseError{Code: v}
				} else {
					ready()
				}
			case "NewMailEvent", "CreatedEvent", "DeletedEvent", "ModifiedEvent", "MovedEvent":
				changed()
			}
		}
	}
}
