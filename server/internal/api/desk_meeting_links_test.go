package api

import (
	"strings"
	"testing"
)

func TestDeskMeetingLinkGroups(t *testing.T) {
	html := "<a href='https://vk.com/a'>Новости</a><a href='https://docs.example.org/plan?key=hidden'>План <strong>обсуждения</strong> &amp; решения</a><a href='https://meet.example.org/join?secret=hidden'>Звонок</a><a href='javascript:alert(0)'>Вход</a><a href='https://user@phish.example.org/'>Вход</a>"
	var d Document
	addMeetingLinks(&d, "", "https://meet.example.org/join?secret=hidden https://docs.example.org/plan?key=hidden", meetingAnchors(html))
	if len(d.Components) != 3 {
		t.Fatal(len(d.Components))
	}
	a, b, c := d.Components[0], d.Components[1], d.Components[2]
	if a.Style != "meeting-join" || a.Actions[0].Label != "Подключиться" || a.Actions[0].Target != "https://meet.example.org/join?secret=hidden" || a.Subtitle != "meet.example.org/join" || b.Title != "План обсуждения & решения" || b.Style != "meeting-material" || c.Style != "meeting-extra" {
		t.Fatalf("группы и подписи %+v", d.Components)
	}
}
func TestDeskMeetingLinkDestinationAndLimit(t *testing.T) {
	html := "<a href='https://vk.com.other.example.com/a'>https://safe.example/?token=hidden</a>"
	anchors := meetingAnchors(strings.Repeat(html, 90))
	if len(anchors) != 32 {
		t.Fatal(len(anchors))
	}
	var d Document
	addMeetingLinks(&d, "", "", anchors)
	if len(d.Components) != 1 || d.Components[0].Title != "" || d.Components[0].Subtitle != "vk.com.other.example.com/a" || d.Components[0].Style != "meeting-material" {
		t.Fatal(d.Components)
	}
}
