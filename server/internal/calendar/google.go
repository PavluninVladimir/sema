package calendar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Collection struct {
	ID, Title, Zone, Account string
	Writable                 bool
}

func (c Collection) Key() string {
	return "google:" + base64.RawURLEncoding.EncodeToString([]byte(c.Account)) + ":" + c.ID
}

type Changes struct {
	Events    []Event
	Cancelled []string
	Cursor    string
}

type Provider interface {
	CalendarList(context.Context) ([]Collection, error)
	Pull(context.Context, Collection, string, time.Time) (Changes, error)
	Write(context.Context, Collection, Event, bool) (Event, error)
	Remove(context.Context, Collection, Event, bool) error
}

type Google struct {
	base  string
	token func(context.Context) (string, error)
	http  *http.Client
}

func NewGoogle(token func(context.Context) (string, error)) *Google {
	return &Google{base: "https://www.googleapis.com/calendar/v3", token: token,
		http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

var (
	ErrCursorExpired = errors.New("срок синхронизации календаря истёк")
	ErrRemoteChanged = errors.New("событие изменилось у провайдера")
)

type googleError struct{ Status int }

func (e googleError) Error() string {
	return fmt.Sprintf("Google Календарь: HTTP %d", e.Status)
}

func (g *Google) CalendarList(ctx context.Context) ([]Collection, error) {
	var list []Collection
	query := url.Values{"maxResults": {"250"}}
	for range 30 {
		var page struct {
			Items []struct {
				ID, Summary, SummaryOverride, TimeZone, AccessRole string
			}
			NextPageToken string
		}
		if err := g.call(ctx, http.MethodGet, "/users/me/calendarList", query, "", nil, &page); err != nil {
			return nil, err
		}
		for _, x := range page.Items {
			title := x.SummaryOverride
			if title == "" {
				title = x.Summary
			}
			list = append(list, Collection{ID: x.ID, Title: title, Zone: x.TimeZone,
				Writable: x.AccessRole == "owner" || x.AccessRole == "writer"})
		}
		if page.NextPageToken == "" {
			return list, nil
		}
		query.Set("pageToken", page.NextPageToken)
	}
	return nil, fmt.Errorf("слишком много страниц календарей")
}

type googleMoment struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type googleGuest struct {
	Email          string `json:"email"`
	Self           bool   `json:"self,omitempty"`
	ResponseStatus string `json:"responseStatus,omitempty"`
}

type googleReminder struct {
	Method  string `json:"method"`
	Minutes int    `json:"minutes"`
}

type googleReminders struct {
	UseDefault bool             `json:"useDefault"`
	Overrides  []googleReminder `json:"overrides,omitempty"`
}

type googleExtendedProperties struct {
	Private map[string]string `json:"private,omitempty"`
}

type googleEvent struct {
	ICalUID       string        `json:"iCalUID,omitempty"`
	OriginalStart *googleMoment `json:"originalStartTime,omitempty"`

	ExtendedProperties *googleExtendedProperties `json:"extendedProperties,omitempty"`
	Transparency       string                    `json:"transparency,omitempty"`
	Visibility         string                    `json:"visibility,omitempty"`
	ID                 string                    `json:"id,omitempty"`
	Etag               string                    `json:"etag,omitempty"`
	Status             string                    `json:"status,omitempty"`
	Summary            string                    `json:"summary"`
	Description        string                    `json:"description"`
	Location           string                    `json:"location"`
	Start              googleMoment              `json:"start"`
	End                googleMoment              `json:"end"`
	RecurringEvent     string                    `json:"recurringEventId,omitempty"`
	Attendees          *[]googleGuest            `json:"attendees,omitempty"`
	Reminders          *googleReminders          `json:"reminders,omitempty"`
	Recurrence         []string                  `json:"recurrence,omitempty"`
}

func googlePath(id string) string { return "/calendars/" + url.PathEscape(id) + "/events" }

func (g *Google) Pull(ctx context.Context, collection Collection, cursor string, now time.Time) (Changes, error) {
	var changes Changes
	query := url.Values{"singleEvents": {"true"}, "showDeleted": {"true"}, "maxResults": {"500"}}
	if cursor == "" {
		query.Set("timeMin", now.AddDate(0, -3, 0).UTC().Format(time.RFC3339))
		query.Set("timeMax", now.AddDate(1, 0, 0).UTC().Format(time.RFC3339))
	} else {
		query.Set("syncToken", cursor)
	}
	for range 40 {
		var page struct {
			Items                        []googleEvent
			NextPageToken, NextSyncToken string
		}
		err := g.call(ctx, http.MethodGet, googlePath(collection.ID), query, "", nil, &page)
		if err != nil {
			if hasGoogleStatus(err, http.StatusGone) && cursor != "" {
				return Changes{}, ErrCursorExpired
			}
			return Changes{}, err
		}
		for _, item := range page.Items {
			if item.Status == "cancelled" {
				changes.Cancelled = append(changes.Cancelled, item.ID)
				continue
			}
			event, err := item.event(collection)
			if err != nil {
				return Changes{}, err
			}
			changes.Events = append(changes.Events, event)
		}
		if page.NextPageToken == "" {
			if page.NextSyncToken == "" {
				return Changes{}, fmt.Errorf("Google не вернул курсор синхронизации")
			}
			changes.Cursor = page.NextSyncToken
			return changes, nil
		}
		query.Set("pageToken", page.NextPageToken)
	}
	return Changes{}, fmt.Errorf("слишком много страниц событий")
}

func (g *Google) Write(ctx context.Context, collection Collection, event Event, notify bool) (Event, error) {
	if !collection.Writable {
		return Event{}, fmt.Errorf("календарь доступен только для чтения")
	}
	method, path := http.MethodPost, googlePath(collection.ID)
	payload := googleEvent{Summary: event.Title, Description: event.Notes, Location: event.Place}
	if event.RemoteID != "" {
		method, path = http.MethodPatch, path+"/"+url.PathEscape(event.RemoteID)
		if event.RemoteVersion == "" {
			return Event{}, ErrRemoteChanged
		}
	} else {
		hash := sha256.Sum256([]byte(event.ID))
		payload.ID = hex.EncodeToString(hash[:16])
	}
	if event.AllDay {
		payload.Start.Date, payload.End.Date = event.StartDate, event.EndDate
	} else {
		payload.Start = googleMoment{DateTime: event.Start.Format(time.RFC3339), TimeZone: event.Zone}
		payload.End = googleMoment{DateTime: event.End.Format(time.RFC3339), TimeZone: event.Zone}
	}
	if notify || event.RemoteID == "" {
		guests := make([]googleGuest, 0, len(event.Attendees))
		for _, addr := range event.Attendees {
			guests = append(guests, googleGuest{Email: addr})
		}
		payload.Attendees = &guests
	}
	if event.RemoteID == "" {
		payload.Recurrence = event.Recurrence
	}
	if event.ReminderMinutes != nil {
		payload.Reminders = &googleReminders{Overrides: []googleReminder{{Method: "popup", Minutes: *event.ReminderMinutes}}}
	}
	query := url.Values{"sendUpdates": {"none"}}
	if notify {
		query.Set("sendUpdates", "all")
	}
	var saved googleEvent
	err := g.call(ctx, method, path, query, event.RemoteVersion, payload, &saved)
	if method == http.MethodPost && err != nil {
		// После потери ответа или при повторе запроса тот же ID уже мог быть создан.
		// Сверка не вызывает отправку приглашений повторно.
		if hasGoogleStatus(err, http.StatusConflict) || !hasHTTPStatus(err) {
			if readErr := g.call(ctx, http.MethodGet, path+"/"+payload.ID, nil, "", nil, &saved); readErr == nil {
				err = nil
			}
		}
	}
	if hasGoogleStatus(err, http.StatusPreconditionFailed) || hasGoogleStatus(err, http.StatusNotFound) {
		return Event{}, ErrRemoteChanged
	}
	if err != nil {
		return Event{}, err
	}
	result, err := saved.event(collection)
	result.ID, result.Revision, result.SourceMessage, result.InviteUID = event.ID, event.Revision, event.SourceMessage, event.InviteUID
	result.InviteSequence = event.InviteSequence
	return result, err
}

func (g *Google) Remove(ctx context.Context, collection Collection, event Event, notify bool) error {
	if !collection.Writable || event.RemoteVersion == "" {
		return fmt.Errorf("запись в календарь недоступна")
	}
	query := url.Values{"sendUpdates": {"none"}}
	if notify {
		query.Set("sendUpdates", "all")
	}
	err := g.call(ctx, http.MethodDelete, googlePath(collection.ID)+"/"+url.PathEscape(event.RemoteID),
		query, event.RemoteVersion, nil, nil)
	switch {
	case hasGoogleStatus(err, http.StatusNotFound), hasGoogleStatus(err, http.StatusGone):
		return nil
	case hasGoogleStatus(err, http.StatusPreconditionFailed):
		return ErrRemoteChanged
	default:
		return err
	}
}

func (item googleEvent) event(collection Collection) (Event, error) {
	var err error
	e := Event{Calendar: collection.Key(), RemoteID: item.ID, RemoteVersion: item.Etag,
		Title: item.Summary, Notes: item.Description, Place: item.Location, Zone: item.Start.TimeZone,
		StartDate: item.Start.Date, EndDate: item.End.Date, AllDay: item.Start.Date != "",
		RecurringID: item.RecurringEvent, Recurrence: item.Recurrence}
	e.AgendaFree = item.Transparency == "transparent"
	e.AgendaUnconfirmed = item.Status == "tentative"
	e.AgendaUID = item.ICalUID
	if original := item.OriginalStart; original != nil {
		if stamp, err := time.Parse(time.RFC3339, original.DateTime); err == nil {
			e.AgendaOccurrence = stamp.UTC().Format(time.RFC3339)
		} else if stamp, err := time.Parse(time.DateOnly, original.Date); err == nil {
			e.AgendaOccurrence = stamp.Format(time.DateOnly)
		}
	}
	if item.ExtendedProperties != nil {
		e.ReservationKey = item.ExtendedProperties.Private[googleReservationProperty]
	}
	if e.Title == "" {
		e.Title = "(без названия)"
	}
	if item.Attendees != nil {
		for _, guest := range *item.Attendees {
			e.Attendees = append(e.Attendees, guest.Email)
			if guest.Self && guest.ResponseStatus == "declined" {
				e.AgendaFree = true
			}
			if guest.Self && guest.ResponseStatus != "" && guest.ResponseStatus != "accepted" {
				e.AgendaUnconfirmed = true
			}
		}
	}
	if item.Reminders != nil {
		for _, reminder := range item.Reminders.Overrides {
			if reminder.Method == "popup" {
				e.ReminderMinutes = &reminder.Minutes
				break
			}
		}
	}
	if e.Zone == "" {
		e.Zone = collection.Zone
	}
	if e.Zone == "" {
		e.Zone = "UTC"
	}
	if !e.AllDay {
		e.Start, err = time.Parse(time.RFC3339, item.Start.DateTime)
		if err == nil {
			e.End, err = time.Parse(time.RFC3339, item.End.DateTime)
		}
	}
	if err != nil || item.ID == "" {
		return Event{}, fmt.Errorf("Google вернул неполное событие")
	}
	return e, nil
}

func (g *Google) call(ctx context.Context, method, path string, query url.Values, version string, payload, result any) error {
	token, err := g.token(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	endpoint := g.base + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	if version != "" {
		req.Header.Set("If-Match", version)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return googleError{Status: resp.StatusCode}
	}
	if result == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(result)
}

func hasGoogleStatus(err error, status int) bool {
	var remote googleError
	return errors.As(err, &remote) && remote.Status == status
}

func hasHTTPStatus(err error) bool {
	var remote googleError
	return errors.As(err, &remote)
}
