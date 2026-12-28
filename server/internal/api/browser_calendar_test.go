package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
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
	const form = `[data-calendar-parity] .cp-detail form.cp-form`
	const save = form + ` button[type=submit]`
	const title = form + ` input[name=title]`
	const place = form + ` input[name=place]`
	mailPoll(t, ctx, "редактор календаря", `document.querySelector(`+jsString(save)+`)?.getClientRects().length > 0`)
	mailClick(t, ctx, save)
	mailPoll(t, ctx, "ошибка обязательного названия", `document.querySelector('[data-calendar-parity] [role=status].cp-error')?.textContent.includes('заполните название')`)
	if err := chromedp.Run(ctx,
		chromedp.SendKeys(title, "Планёрка", chromedp.ByQuery),
		chromedp.SendKeys(place, "Кабинет", chromedp.ByQuery),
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
	waitScreen(t, ctx, "calendar:event~"+events[0].ID)
	mailPoll(t, ctx, "открыто сохранённое событие", `document.querySelector(`+jsString(title)+`)?.value === 'Планёрка'`)
	const updatedTitle = "Встреча команды"
	keys := kb.End + strings.Repeat(kb.Backspace, len([]rune(events[0].Title))) + updatedTitle
	if err := chromedp.Run(ctx,
		chromedp.Click(title, chromedp.ByQuery),
		chromedp.SendKeys(title, keys, chromedp.ByQuery),
	); err != nil {
		t.Fatal(err)
	}
	var typed string
	if err := chromedp.Run(ctx, chromedp.Value(title, &typed, chromedp.ByQuery)); err != nil || typed != updatedTitle {
		t.Fatalf("в редакторе название %q вместо %q: %v", typed, updatedTitle, err)
	}
	mailClick(t, ctx, save)
	const heading = `document.querySelector('[data-calendar-parity] .cp-detail h1')?.textContent`
	var refreshed bool
	refreshErr := chromedp.Run(ctx, chromedp.Poll(heading+` === `+jsString(updatedTitle), &refreshed,
		chromedp.WithPollingTimeout(10*time.Second)))
	event, err := st.CalendarEvent(events[0].ID)
	if refreshErr != nil || !refreshed {
		var editor []string
		_ = chromedp.Run(ctx, chromedp.Evaluate(`[`+heading+` || '', document.querySelector('[data-calendar-parity] [role=status]')?.textContent || '']`, &editor))
		t.Fatalf("редактор не обновился: заголовок и статус %q, в базе %q (версия %d, ошибка %v): %v",
			editor, event.Title, event.Revision, err, refreshErr)
	}
	if err != nil || event.Title != updatedTitle || event.Place != "Кабинет" || event.Revision != 2 {
		t.Fatalf("обновлённое событие: %+v, %v", event, err)
	}
	month := "calendar:month~" + day
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(390, 844), chromedp.Navigate(server.URL+"/#screen="+month)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, month)
	mailPoll(t, ctx, "событие месяца на телефоне", `[...document.querySelectorAll('[data-calendar-parity] .cp-month .cp-date')].some(cell => cell.getClientRects().length && cell.textContent.includes('Встреча команды'))`)
}
