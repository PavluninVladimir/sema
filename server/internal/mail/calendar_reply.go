package mail

import (
	"mime"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// DecodeHeader handles encoded words left by IMAP and by older archive entries.
// Never turn encoded control characters into new headers when quoting a letter.
func DecodeHeader(s string) string {
	if !strings.Contains(s, "=?") {
		return s
	}
	dec := mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
	v, err := dec.DecodeHeader(s)
	if err != nil || !utf8.ValidString(v) {
		return s
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(v, "\x00", " ")), " ")
}

var (
	// Older snippets have no line breaks. Restore only recognizable property
	// boundaries, never apply this heuristic to an ordinary message.
	flatProperty   = regexp.MustCompile("(?i) +((?:BEGIN|END|METHOD|PRODID|VERSION|ATTENDEE|ORGANIZER|SUMMARY|COMMENT|DESCRIPTION|DTSTART|DTEND|RECURRENCE-ID|UID|CLASS|PRIORITY|DTSTAMP|SEQUENCE|LOCATION|RRULE|EXDATE|RDATE|TRANSP|STATUS|CREATED|LAST-MODIFIED|X-[A-Z0-9-]+)[:;])")
	attendeeParam  = regexp.MustCompile("(?i);(CN|PARTSTAT)=(\"[^\"]*\"|[^;:]*)")
	calendarText   = strings.NewReplacer("\\\\", "\\", "\\n", "\n", "\\N", "\n", "\\,", ",", "\\;", ";")
	unfoldCalendar = strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "")
)

type CalendarReply struct {
	Participant, Text string
}

// ParseCalendarReply is display-only. The attendee is never a reply address.
// A preview may end in the middle of the first event.
func ParseCalendarReply(raw string) CalendarReply {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "\ufeff"))
	const prefix = "BEGIN:VCALENDAR"
	if len(raw) < len(prefix) || len(raw) > 1<<20 || !strings.EqualFold(raw[:len(prefix)], prefix) {
		return CalendarReply{}
	}
	if !strings.ContainsAny(raw, "\r\n") {
		raw = flatProperty.ReplaceAllString(raw, "\n$1")
	} else {
		raw = unfoldCalendar.Replace(raw)
	}
	var reply, inside bool
	var person, state, summary, comment, zone string
	var start, end, occurrence time.Time
	var endZone, occurrenceZone string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.EqualFold(line, "END:VEVENT") || strings.EqualFold(line, "BEGIN:VALARM") {
			break
		}
		if !inside {
			if strings.EqualFold(line, "METHOD:REPLY") {
				reply = true
			}
			if strings.EqualFold(line, "BEGIN:VEVENT") {
				inside = true
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name, params, _ := strings.Cut(key, ";")
		switch strings.ToUpper(name) {
		case "ATTENDEE":
			if person != "" || state != "" {
				continue
			}
			for _, m := range attendeeParam.FindAllStringSubmatch(key, -1) {
				v := strings.Trim(m[2], "\" ")
				if strings.EqualFold(m[1], "CN") {
					person = v
				} else {
					state = strings.ToUpper(v)
				}
			}
			if person == "" && strings.HasPrefix(strings.ToLower(value), "mailto:") {
				person = strings.TrimSpace(value[7:])
			}
		case "COMMENT":
			comment = strings.TrimSpace(calendarText.Replace(value))
		case "SUMMARY":
			summary = strings.TrimSpace(calendarText.Replace(value))
		case "DTSTART":
			start, zone = replyTime(value, params)
		case "DTEND":
			end, endZone = replyTime(value, params)
		case "RECURRENCE-ID":
			occurrence, occurrenceZone = replyTime(value, params)
		}
	}
	if !reply || !inside {
		return CalendarReply{}
	}
	// Some archived snippets lost '=DE' in PARTSTAT=DECLINED during MIME cleanup.
	// Only use an explicit response prefix as fallback. STATUS is the event's state.
	if tag, title, ok := strings.Cut(summary, ":"); ok {
		fallback := map[string]string{"declined": "DECLINED", "accepted": "ACCEPTED", "tentative": "TENTATIVE", "tentatively accepted": "TENTATIVE"}[strings.ToLower(tag)]
		if fallback != "" {
			if state == "" {
				state = fallback
			}
			summary = strings.TrimSpace(title)
		}
	}
	label := map[string]string{"DECLINED": "Отклонено", "ACCEPTED": "Принято", "TENTATIVE": "Под вопросом"}[state]
	if label == "" {
		label = "Ответ на приглашение"
	}
	if person != "" {
		label += " · " + person
	}
	lines := []string{label}
	if summary != "" {
		lines = append(lines, summary)
	}
	if start.IsZero() {
		start, zone = occurrence, occurrenceZone
	}
	if !start.IsZero() {
		stamp := start.Format("02.01.2006 15:04")
		if endZone == zone && end.After(start) {
			if start.Format(time.DateOnly) == end.Format(time.DateOnly) {
				stamp += "–" + end.Format("15:04")
			} else {
				stamp += " – " + end.Format("02.01.2006 15:04")
			}
		}
		if zone != "" {
			stamp += " (" + zone + ")"
		}
		lines = append(lines, stamp)
	}
	if comment != "" {
		lines = append(lines, "", comment)
	}
	return CalendarReply{Participant: person, Text: strings.Join(lines, "\n")}
}

func replyTime(value, params string) (time.Time, string) {
	var zone string
	for p := range strings.SplitSeq(params, ";") {
		if k, v, _ := strings.Cut(p, "="); strings.EqualFold(k, "TZID") {
			zone = strings.Trim(v, "\"")
		}
	}
	if zone == "Russian Standard Time" {
		zone = "Москва"
	}
	if strings.HasSuffix(value, "Z") {
		zone = "UTC"
	}
	at, _ := time.Parse("20060102T150405", strings.TrimSuffix(value, "Z"))
	return at, zone
}

// ShowCalendarReply prefers ordinary correspondence over a calendar alternative.
func (b *RichBody) ShowCalendarReply(fallback string) {
	if reply := ParseCalendarReply(b.Text); reply.Text != "" {
		if b.HTML != "" {
			if htmlText := TextFromHTML(b.HTML); htmlText != "" && ParseCalendarReply(htmlText).Text == "" {
				b.Text = htmlText
				return
			}
		}
		b.Text, b.HTML = reply.Text, ""
	} else if strings.TrimSpace(b.Text) == "" && b.HTML == "" && fallback != "" {
		b.Text = fallback
	}
}
