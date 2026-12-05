package calendar

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type invitationField struct{ params, value string }

func Invitation(data []byte, draft Event) (Event, error) {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if len(lines) > 0 && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			lines[len(lines)-1] += line[1:]
		} else {
			lines = append(lines, strings.TrimSuffix(line, "\r"))
		}
	}
	fields := map[string]invitationField{}
	inside, closed := false, false
	for _, line := range lines {
		if strings.EqualFold(line, "BEGIN:VEVENT") {
			if inside || closed {
				return draft, fmt.Errorf("приглашение содержит несколько событий")
			}
			inside = true
			continue
		}
		if strings.EqualFold(line, "END:VEVENT") {
			inside, closed = false, true
			continue
		}
		if !inside {
			continue
		}
		header, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name, params, _ := strings.Cut(header, ";")
		name = strings.ToUpper(name)
		switch name {
		case "RRULE", "RDATE", "EXDATE":
			draft.Recurrence = append(draft.Recurrence, line)
		case "ATTENDEE":
			if addr, ok := strings.CutPrefix(strings.ToLower(value), "mailto:"); ok && addr != "" {
				draft.Attendees = append(draft.Attendees, strings.TrimSpace(value[len("mailto:"):]))
			}
		default:
			fields[name] = invitationField{params: params, value: value}
		}
	}
	if !closed || fields["DTSTART"].value == "" || strings.EqualFold(fields["STATUS"].value, "CANCELLED") {
		return draft, fmt.Errorf("приглашение без активного события")
	}
	if summary := fields["SUMMARY"].value; summary != "" {
		draft.Title = calendarUnescape(summary)
	}
	draft.Place = calendarUnescape(fields["LOCATION"].value)
	draft.Notes = calendarUnescape(fields["DESCRIPTION"].value)
	draft.InviteUID = fields["UID"].value
	if instance := fields["RECURRENCE-ID"].value; instance != "" && draft.InviteUID != "" {
		draft.InviteUID += "\x1f" + instance
	}
	if version, err := strconv.Atoi(fields["SEQUENCE"].value); err == nil && version >= 0 {
		draft.InviteSequence = version
	}
	start, end := fields["DTSTART"], fields["DTEND"]
	if len(start.value) == len("20060102") {
		day, err := time.Parse("20060102", start.value)
		if err != nil {
			return draft, err
		}
		last := day.AddDate(0, 0, 1)
		if end.value != "" {
			last, err = time.Parse("20060102", end.value)
			if err != nil || !last.After(day) {
				return draft, fmt.Errorf("некорректная дата завершения приглашения")
			}
		}
		draft.AllDay, draft.StartDate, draft.EndDate = true, day.Format(time.DateOnly), last.Format(time.DateOnly)
		return draft, nil
	}
	at, zone, err := invitationTime(start, draft.Zone)
	if err != nil {
		return draft, nil // остальные поля остаются в форме для ручной проверки
	}
	until := at.Add(time.Hour)
	if end.value != "" {
		until, _, err = invitationTime(end, zone)
		if err != nil || !until.After(at) {
			return draft, nil
		}
	}
	draft.Start, draft.End, draft.Zone = at, until, zone
	return draft, nil
}

func invitationTime(field invitationField, fallback string) (time.Time, string, error) {
	if strings.HasSuffix(field.value, "Z") {
		at, err := time.Parse("20060102T150405Z", field.value)
		return at, "UTC", err
	}
	zone := fallback
	for _, param := range strings.Split(field.params, ";") {
		key, value, _ := strings.Cut(param, "=")
		if strings.EqualFold(key, "TZID") {
			zone = strings.Trim(value, `"`)
		}
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, "", err
	}
	at, err := time.ParseInLocation("20060102T150405", field.value, location)
	return at, zone, err
}

func calendarUnescape(s string) string {
	return strings.NewReplacer(`\\`, "\\", `\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";").Replace(s)
}
