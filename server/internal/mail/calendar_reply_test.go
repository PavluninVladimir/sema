package mail

import (
	"strings"
	"testing"
)

const calendarFixture = "BEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nVERSION:2.0\r\nBEGIN:VTIMEZONE\r\nDTSTART:16010101T000000\r\nEND:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\nATTENDEE;PARTSTAT=DECLINED;CN=\"Анна Иванова\":MA\r\n ILTO:anna@example.org\r\n" +
	"COMMENT;LANGUAGE=ru-RU:Не смогу\\, уже занята.\\nОбсудим завтра?\r\nUID:private-id\r\n" +
	"SUMMARY;LANGUAGE=ru-RU:Declined: План докум\r\n ентов\r\nRECURRENCE-ID;TZID=Russian Standard Time:20261231T110000\r\n" +
	"DTSTART;TZID=Russian Standard Time:20261231T110000\r\nDTEND;TZID=Russian Standard Time:20261231T120000\r\nSTATUS:CONFIRMED\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestCalendarReply(t *testing.T) {
	got := ParseCalendarReply(calendarFixture)
	if got.Participant != "Анна Иванова" || got.Text != "Отклонено · Анна Иванова\nПлан документов\n31.12.2026 11:00–12:00 (Москва)\n\nНе смогу, уже занята.\nОбсудим завтра?" {
		t.Fatalf("%+v", got)
	}
	for state, want := range map[string]string{"ACCEPTED": "Принято", "TENTATIVE": "Под вопросом", "NEEDS-ACTION": "Ответ на приглашение"} {
		// A contradictory SUMMARY must not override explicit PARTSTAT.
		changed := strings.Replace(calendarFixture, "PARTSTAT=DECLINED", "PARTSTAT="+state, 1)
		if text := ParseCalendarReply(changed).Text; !strings.HasPrefix(text, want+" · ") {
			t.Fatalf("%s: %q", state, text)
		}
	}
	for _, raw := range []string{"См. пример:\n" + calendarFixture, strings.Replace(calendarFixture, "METHOD:REPLY", "METHOD:REQUEST", 1), strings.Replace(calendarFixture, "METHOD:REPLY", "METHOD:CANCEL", 1), "BEGIN:VCALENDAR\nMETHOD:REPLY\n"} {
		if got := ParseCalendarReply(raw); got.Text != "" {
			t.Fatal(got)
		}
	}
	b := RichBody{"Текст письма", "<p>Текст письма</p>"}
	copy := b
	b.ShowCalendarReply(got.Text)
	if b != copy {
		t.Fatal("calendar shadowed real body")
	}
}
func TestDecodeHeader(t *testing.T) {
	for raw, want := range map[string]string{
		"=?koi8-r?B?RGVjbGluZWQ6IPDMwc4=?= =?koi8-r?Q?s2.0?=": "Declined: Планs2.0",
		"=?windows-1251?Q?=C0=ED=ED=E0?=":                     "Анна",
		"Re: Обычное письмо":                                  "Re: Обычное письмо",
		"=?unknown-41?Q?abc?=":                                "=?unknown-41?Q?abc?=",
		"=?UTF-8?Q?OK=0D=0ABcc=3A_test?=":                     "OK Bcc: test",
	} {
		if got := DecodeHeader(raw); got != want {
			t.Fatalf("%q -> %q want %q", raw, got, want)
		}
	}
}
