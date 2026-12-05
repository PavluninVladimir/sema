package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestBrowserCalendarLocalEvent(t *testing.T) {
	serversBrowserOnly(t)
	s, st := testServer(t)
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	day := time.Now().AddDate(0, 0, 1).Format(time.DateOnly)
	screen := "calendar:new~" + day
	ctx := serversDesktop(t, server.URL, screen)
	waitScreen(t, ctx, screen)
	const form = `form:has(button[value^="calendar_save|"])`
	const save = form + " button[value^=calendar_save]"
	if err := chromedp.Run(ctx, chromedp.WaitVisible(form, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	mailClick(t, ctx, save)
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(form+" [role=alert]", chromedp.ByQuery),
		chromedp.SendKeys(form+" input[name=title]", "Планёрка", chromedp.ByQuery),
		chromedp.SendKeys(form+" input[name=place]", "Кабинет", chromedp.ByQuery),
	); err != nil {
		t.Fatal(err)
	}
	mailClick(t, ctx, save)
	mailPoll(t, ctx, "записанное событие", `screenNow().startsWith("calendar:event~")`)
	now := time.Now()
	events, err := st.CalendarEvents(now.AddDate(0, 0, -1), now.AddDate(0, 0, 3))
	if err != nil || len(events) != 1 || events[0].Title != "Планёрка" || events[0].Place != "Кабинет" {
		t.Fatalf("события: %+v, %v", events, err)
	}
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('[name=title]').value = 'Встреча команды'`, nil)); err != nil {
		t.Fatal(err)
	}
	mailClick(t, ctx, save)
	mailPoll(t, ctx, "изменённое событие", `document.querySelector('#screen h1')?.textContent === 'Встреча команды'`)
	event, err := st.CalendarEvent(events[0].ID)
	if err != nil || !strings.Contains(event.Title, "Встреча") || event.Revision != 2 {
		t.Fatalf("обновлённое событие: %+v, %v", event, err)
	}
	month := "calendar:month~" + day
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(390, 844), chromedp.Navigate(server.URL+"/#screen="+month)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, month)
	mailPoll(t, ctx, "событие месяца на телефоне", `document.querySelector('#feed')?.textContent.includes('Встреча команды')`)
}
