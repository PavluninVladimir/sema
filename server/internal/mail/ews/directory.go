package ews

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

type Person struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}
type Contact struct {
	Name       string `json:"name,omitempty"`
	Job        string `json:"job,omitempty"`
	Department string `json:"department,omitempty"`
	Company    string `json:"company,omitempty"`
	Phone      string `json:"phone,omitempty"`
}
type resolution struct {
	Job        string `xml:"Contact>JobTitle"`
	Department string `xml:"Contact>Department"`
	Company    string `xml:"Contact>CompanyName"`
	Phones     []struct {
		Key    string `xml:"Key,attr"`
		Number string `xml:",chardata"`
	} `xml:"Contact>PhoneNumbers>Entry"`
	Name      string   `xml:"Mailbox>Name"`
	Routing   string   `xml:"Mailbox>RoutingType"`
	Email     string   `xml:"Mailbox>EmailAddress"`
	Display   string   `xml:"Contact>DisplayName"`
	Addresses []string `xml:"Contact>EmailAddresses>Entry"`
}

func SMTPAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= 320 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// ResolveNames can return a Warning with a perfectly useful list of candidates.
func (c *Client) ResolveNames(ctx context.Context, query string) ([]Person, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 2 || len(query) > 320 || strings.IndexFunc(query, unicode.IsControl) >= 0 {
		return nil, fmt.Errorf("укажите часть имени или адреса")
	}
	var env envelope
	q := `<m:ResolveNames ReturnFullContactData="true" SearchScope="ActiveDirectoryContacts"><m:UnresolvedEntry>` + esc(query) + `</m:UnresolvedEntry></m:ResolveNames>`
	if err := c.call(ctx, q, &env); err != nil {
		return nil, err
	}
	var out []Person
	seen := map[string]bool{}
	for _, msg := range env.Body.Resp.Messages.List {
		if msg.Code == "ErrorNameResolutionNoResults" {
			continue
		}
		if err := msg.err(); err != nil {
			return nil, err
		}
		for _, r := range msg.Resolutions {
			name := strings.TrimSpace(r.Name)
			if name == "" {
				name = strings.TrimSpace(r.Display)
			}
			addresses := r.Addresses
			if r.Routing == "" || strings.EqualFold(r.Routing, "SMTP") {
				addresses = append([]string{r.Email}, addresses...)
			}
			for _, raw := range addresses {
				addr := strings.TrimSpace(raw)
				if len(addr) >= 5 && strings.EqualFold(addr[:5], "smtp:") {
					addr = addr[5:]
				}
				key := strings.ToLower(addr)
				if !SMTPAddress(addr) || seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, Person{Name: name, Email: addr})
				if len(out) == 24 {
					return out, nil
				}
			}
		}
	}
	return out, nil
}

func (c *Client) UserPhoto(ctx context.Context, email string) ([]byte, error) {
	if !SMTPAddress(email) {
		return nil, fmt.Errorf("нет почтового адреса")
	}
	var response envelope
	err := c.call(ctx, "<m:GetUserPhoto><m:Email>"+esc(email)+"</m:Email><m:SizeRequested>HR96x96</m:SizeRequested></m:GetUserPhoto>", &response)
	if err != nil {
		return nil, err
	}
	r := response.Body.Resp
	if r.Class != "Success" || r.PhotoCode != "NoError" || len(r.PictureData) > 512<<10 {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(r.PictureData))
}

// ResolveNames is a fuzzy search. Never display a different person's
// contact information, including when there was only one suggestion.
func (c *Client) SenderContact(ctx context.Context, email string) (*Contact, error) {
	if !SMTPAddress(email) {
		return nil, fmt.Errorf("нет почтового адреса")
	}
	var response envelope
	err := c.call(ctx, "<m:ResolveNames ReturnFullContactData=\"true\" SearchScope=\"ActiveDirectoryContacts\"><m:UnresolvedEntry>"+esc(email)+"</m:UnresolvedEntry></m:ResolveNames>", &response)
	if err != nil {
		return nil, err
	}
	for _, msg := range response.Body.Resp.Messages.List {
		if msg.Code == "ErrorNameResolutionNoResults" {
			continue
		}
		if err := msg.err(); err != nil {
			return nil, err
		}
		for _, r := range msg.Resolutions {
			for _, raw := range append(r.Addresses, r.Email) {
				addr := strings.TrimSpace(raw)
				if len(addr) > 5 && strings.EqualFold(addr[:5], "smtp:") {
					addr = addr[5:]
				}
				if !strings.EqualFold(addr, email) {
					continue
				}
				card := &Contact{Name: r.Display, Job: r.Job, Company: r.Company, Department: r.Department}
				if card.Name == "" {
					card.Name = r.Name
				}
				for _, ph := range r.Phones {
					if ph.Key == "BusinessPhone" {
						card.Phone = ph.Number
						break
					}
				}
				return card, nil
			}
		}
	}
	return nil, nil
}

type busyResponse struct {
	Class struct {
		Status string `xml:"ResponseClass,attr"`
		Code   string `xml:"ResponseCode"`
	} `xml:"ResponseMessage"`
	Slots string `xml:"FreeBusyView>MergedFreeBusy"`
}

const unknownBusy = "Нет данных"

func (r busyResponse) state(count int) string {
	s := strings.TrimSpace(r.Slots)
	if count < 1 || r.Class.Status != "Success" || r.Class.Code != "NoError" || len(s) != count || strings.Trim(s, "0123") != "" {
		return unknownBusy
	}
	if strings.Contains(s, "3") {
		return "Вне офиса"
	}
	if strings.Contains(s, "2") {
		return "Занят"
	}
	if strings.Contains(s, "1") {
		return "Под вопросом"
	}
	return "Свободен"
}

func (c *Client) Availability(ctx context.Context, emails []string, from, to time.Time) ([]string, error) {
	rows, err := c.freeBusy(ctx, emails, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	const step = 15 * time.Minute
	for i, r := range rows {
		out[i] = r.state(int((to.Sub(from) + step - 1) / step))
	}
	return out, nil
}

// DaySlots returns one byte per local quarter hour. Missing or ambiguous
// wall times (clock changes) are unknown, never silently free.
func (c *Client) DaySlots(ctx context.Context, emails []string, day time.Time) ([]string, error) {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	end := start.AddDate(0, 0, 1)
	rows, err := c.freeBusy(ctx, emails, start, end)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.daySlots(start, end)
	}
	return out, nil
}

func (r busyResponse) daySlots(start, end time.Time) string {
	slots := []byte(strings.Repeat("4", 96))
	var seen [96]bool
	data := strings.TrimSpace(r.Slots)
	const step = 15 * time.Minute
	if r.Class.Status != "Success" || r.Class.Code != "NoError" || time.Duration(len(data))*step != end.Sub(start) {
		return string(slots)
	}
	for j := 0; j < len(data); j++ {
		at := start.Add(time.Duration(j) * step)
		k := 4*at.Hour() + at.Minute()/15
		if !seen[k] && data[j] >= '0' && data[j] <= '3' {
			slots[k] = data[j]
		} else {
			slots[k] = '4'
		}
		seen[k] = true
	}
	return string(slots)
}

// UTC keeps both ends unambiguous over daylight saving transitions.
// Request only merged availability, never other people's meeting details.
const MaxCalendars = 100

func (c *Client) freeBusy(ctx context.Context, emails []string, from, to time.Time) ([]busyResponse, error) {
	if len(emails) < 1 || len(emails) > MaxCalendars || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return nil, fmt.Errorf("проверьте участников и интервал")
	}
	for _, email := range emails {
		if !SMTPAddress(email) {
			return nil, fmt.Errorf("проверьте адрес")
		}
	}
	// Keep at most two requests in flight, with one shared time budget.
	// The response order is positional, including unavailable calendars.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	const size = 32
	out := make([]busyResponse, len(emails))
	var wg sync.WaitGroup
	var failures [2]error
	for worker := 0; worker < 2; worker++ {
		wg.Go(func() {
			for i := worker * size; i < len(emails); i += size * 2 {
				if ctx.Err() != nil {
					break
				}
				end := min(len(emails), i+size)
				rows, err := c.requestBusy(ctx, emails[i:end], from, to)
				if err != nil {
					failures[worker] = err
					if errors.Is(err, ErrLoginRefused) {
						cancel()
						break
					}
					continue
				}
				copy(out[i:end], rows)
			}
		})
	}
	wg.Wait()
	for _, err := range failures {
		if errors.Is(err, ErrLoginRefused) {
			return nil, err
		}
	}
	for _, r := range out {
		if r.Class.Status != "" {
			return out, nil
		}
	}
	return out, errors.Join(failures[:]...)
}

func (c *Client) requestBusy(ctx context.Context, emails []string, from, to time.Time) ([]busyResponse, error) {
	var q strings.Builder
	q.WriteString(`<m:GetUserAvailabilityRequest><t:TimeZone><t:Bias>0</t:Bias>`)
	for i, tag := range []string{"StandardTime", "DaylightTime"} {
		fmt.Fprintf(&q, `<t:%s><t:Bias>0</t:Bias><t:Time>00:00:00</t:Time><t:DayOrder>1</t:DayOrder><t:Month>%d</t:Month><t:DayOfWeek>Sunday</t:DayOfWeek></t:%s>`, tag, 1+6*i, tag)
	}
	q.WriteString(`</t:TimeZone><m:MailboxDataArray>`)
	for _, email := range emails {
		q.WriteString(`<t:MailboxData><t:Email><t:Address>` + esc(email) + `</t:Address></t:Email><t:AttendeeType>Required</t:AttendeeType><t:ExcludeConflicts>false</t:ExcludeConflicts></t:MailboxData>`)
	}
	const clock = "2006-01-02T15:04:05"
	fmt.Fprintf(&q, `</m:MailboxDataArray><t:FreeBusyViewOptions><t:TimeWindow><t:StartTime>%s</t:StartTime><t:EndTime>%s</t:EndTime></t:TimeWindow><t:MergedFreeBusyIntervalInMinutes>15</t:MergedFreeBusyIntervalInMinutes><t:RequestedView>MergedOnly</t:RequestedView></t:FreeBusyViewOptions></m:GetUserAvailabilityRequest>`, from.UTC().Format(clock), to.UTC().Format(clock))
	var env envelope
	if err := c.call(ctx, q.String(), &env); err != nil {
		return nil, err
	}
	rows := env.Body.Resp.Busy
	if len(rows) != len(emails) {
		return make([]busyResponse, len(emails)), nil
	}
	return rows, nil
}

// MeetingPeople reads only the roster of the cached invitation, never a
// participant's calendar items. A replacement or edited meeting needs a refresh.
func (c *Client) MeetingPeople(ctx context.Context, id, version string) ([]Person, error) {
	if id == "" || version == "" {
		return nil, fmt.Errorf("нет версии приглашения")
	}
	var env envelope
	q := "<m:GetItem><m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>"
	for _, field := range []string{"Organizer", "RequiredAttendees", "OptionalAttendees", "IsCancelled"} {
		q += "<t:FieldURI FieldURI=\"calendar:" + field + "\"/>"
	}
	q += "</t:AdditionalProperties></m:ItemShape><m:ItemIds>" + itemIDsXML([]string{id}) + "</m:ItemIds></m:GetItem>"
	if err := c.call(ctx, q, &env); err != nil {
		return nil, err
	}
	rows := env.Body.Resp.Messages.List
	if len(rows) != 1 || rows[0].XMLName.Local != "GetItemResponseMessage" || rows[0].Class != "Success" || len(rows[0].Items.List) != 1 {
		return nil, fmt.Errorf("участники недоступны")
	}
	it := rows[0].Items.List[0]
	if it.XMLName.Local != "CalendarItem" || it.ID.ID != id || it.ID.ChangeKey != version || it.CalendarCancelled {
		return nil, fmt.Errorf("встреча изменилась")
	}
	var out []Person
	lists := append([]mailboxList{it.Organizer}, it.Required...)
	for _, l := range append(lists, it.Optional...) {
		if len(l.List) == 0 {
			out = append(out, Person{Name: "Участник без адреса"})
		}
		for _, a := range l.addresses() {
			if (a.Routing == "" || a.Routing == "SMTP") && SMTPAddress(a.Email) {
				out = append(out, Person{Name: a.Name, Email: a.Email})
			} else {
				// Не считаем занятость известной, если Exchange отдал только внутренний идентификатор.
				out = append(out, Person{Name: a.Name})
			}
		}
	}
	return out, nil
}
