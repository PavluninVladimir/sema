package ews

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"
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

// UTC keeps both ends unambiguous over daylight saving transitions.
// Request only merged availability, never other people's meeting details.
func (c *Client) Availability(ctx context.Context, emails []string, from, to time.Time) ([]string, error) {
	if len(emails) < 1 || len(emails) > 32 || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return nil, fmt.Errorf("проверьте участников и интервал")
	}
	var q strings.Builder
	q.WriteString(`<m:GetUserAvailabilityRequest><t:TimeZone><t:Bias>0</t:Bias>`)
	for i, tag := range []string{"StandardTime", "DaylightTime"} {
		fmt.Fprintf(&q, `<t:%s><t:Bias>0</t:Bias><t:Time>00:00:00</t:Time><t:DayOrder>1</t:DayOrder><t:Month>%d</t:Month><t:DayOfWeek>Sunday</t:DayOfWeek></t:%s>`, tag, 1+6*i, tag)
	}
	q.WriteString(`</t:TimeZone><m:MailboxDataArray>`)
	for _, email := range emails {
		if !SMTPAddress(email) {
			return nil, fmt.Errorf("проверьте адрес")
		}
		q.WriteString(`<t:MailboxData><t:Email><t:Address>` + esc(email) + `</t:Address></t:Email><t:AttendeeType>Required</t:AttendeeType><t:ExcludeConflicts>false</t:ExcludeConflicts></t:MailboxData>`)
	}
	const clock = "2006-01-02T15:04:05"
	fmt.Fprintf(&q, `</m:MailboxDataArray><t:FreeBusyViewOptions><t:TimeWindow><t:StartTime>%s</t:StartTime><t:EndTime>%s</t:EndTime></t:TimeWindow><t:MergedFreeBusyIntervalInMinutes>15</t:MergedFreeBusyIntervalInMinutes><t:RequestedView>MergedOnly</t:RequestedView></t:FreeBusyViewOptions></m:GetUserAvailabilityRequest>`, from.UTC().Format(clock), to.UTC().Format(clock))
	var env envelope
	if err := c.call(ctx, q.String(), &env); err != nil {
		return nil, err
	}
	rows := env.Body.Resp.Busy
	out := make([]string, len(emails))
	const step = 15 * time.Minute
	for i := range emails {
		out[i] = unknownBusy
		if len(rows) == len(emails) {
			out[i] = rows[i].state(int((to.Sub(from) + step - 1) / step))
		}
	}
	return out, nil
}
