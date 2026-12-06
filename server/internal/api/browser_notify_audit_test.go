package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Уведомления на телефоне по аудиту 5 декабря 2026 (ux-audit-fixes 2.8,
// 7.5, 7.11, 7.12, 7.15) в настоящем Chrome на 390×844.

func notifyPhoneFixtures(t *testing.T) (*Server, []int64) {
	t.Helper()
	s, st := testServer(t)
	var ids []int64
	for i := 0; i < 9; i++ {
		n := &store.Notification{Key: fmt.Sprintf("balance:p%d", i), Source: "core", Level: "warn",
			Title:   fmt.Sprintf("На счёте провайдера %d не хватает денег на следующий месяц работы моделей", i),
			Summary: "остаток ниже порога, вызовы скоро перестанут проходить",
			Fields:  []store.NotifyField{{Label: "Причина", Value: "остаток $2 при пороге $5"}, {Label: "Провайдер", Value: fmt.Sprintf("p%d", i)}}}
		id, err := st.PutNotification(n)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return s, ids
}

func TestBrowserNotificationsPhone(t *testing.T) {
	uxSkip(t)
	s, ids := notifyPhoneFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 3*time.Minute)
	// сдвиг раскладки копится с первой отрисовки «Уведомлений» (7.15)
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`window.__cls = 0; new PerformanceObserver((l) => {
		  for (const e of l.getEntries()) if (!e.hadRecentInput) window.__cls += e.value; }).observe({type: 'layout-shift', buffered: true});`).Do(c)
		return err
	}), chromedp.Navigate(srv.URL+"/?ux=notify#screen=notifications")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, notifyScreen)

	// 7.12: строка 72–88 px, на экран входит не меньше шести записей
	var fit struct {
		Rows    int       `json:"rows"`
		Heights []float64 `json:"heights"`
	}
	uxRun(t, ctx, `(() => { const vh = window.innerHeight;
	  const bar = document.querySelector('.phone-tabs, nav.tabbar'); const bottom = bar ? bar.getBoundingClientRect().top : vh;
	  const rows = [...document.querySelectorAll('#feed .row.notify')];
	  return { rows: rows.filter((r) => { const b = r.getBoundingClientRect(); return b.top >= 0 && b.bottom <= bottom; }).length,
	    heights: rows.map((r) => Math.round(r.getBoundingClientRect().height)) }; })()`, &fit)
	if fit.Rows < 6 {
		t.Errorf("на экран входит %d записей, ждали не меньше шести; высоты %v", fit.Rows, fit.Heights)
	}
	for _, h := range fit.Heights {
		if h < 72 || h > 88 {
			t.Errorf("высота строки %v вне 72–88: %v", h, fit.Heights)
			break
		}
	}

	// касание — шторка с полным текстом и действиями
	first := fmt.Sprintf(`document.querySelector('[data-hl="r:notify-%d"] .row.notify')`, ids[len(ids)-1])
	if err := chromedp.Run(ctx, chromedp.Evaluate(first+`.querySelector('.body').click()`, nil)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "шторка открылась", `(() => { const d = document.querySelector('dialog.notify-sheet[open]');
	  return !!d && [...d.querySelectorAll('button.action, summary.action')].some((b) => b.textContent.trim() === 'Готово') &&
	    d.textContent.includes('остаток $2 при пороге $5'); })()`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`[...document.querySelectorAll('dialog.notify-sheet .sheet-actions button')].find((b) => b.textContent === 'Закрыть').click()`, nil)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "шторка закрылась", `!document.querySelector('dialog.notify-sheet[open]')`)

	// 2.8: смахивание влево — «Готово»; на месте — «Закрыто · Вернуть» (7.5)
	var box struct{ X, Y, W float64 }
	uxRun(t, ctx, `(() => { `+first+`.scrollIntoView({block: 'center'}); const b = `+first+`.getBoundingClientRect(); return {X: b.left, Y: b.top + b.height / 2, W: b.width}; })()`, &box)
	if err := touch(ctx, box.X+box.W-40, box.Y, box.X+box.W-200, box.Y, 10, 0); err != nil {
		t.Fatal(err)
	}
	closed := ids[len(ids)-1]
	uxPoll(t, ctx, "после смахивания запись закрыта и есть «Вернуть»", fmt.Sprintf(
		`!document.querySelector('[data-hl="r:notify-%d"]') && !!document.querySelector('#sec-notify-undo [data-hl="r:undo-%d"]')`, closed, closed))
	// «Вернуть» уходит само через пять секунд
	var gone bool
	if err := chromedp.Run(ctx, chromedp.Poll(`!document.querySelector('#sec-notify-undo')`, &gone, chromedp.WithPollingTimeout(9*time.Second))); err != nil || !gone {
		t.Errorf("«Закрыто · Вернуть» не ушло за пять секунд: %v", err)
	}

	// смахивание вправо — «Позже»: запись уезжает в «Скоро»
	second := ids[len(ids)-2]
	sel := fmt.Sprintf(`document.querySelector('[data-hl="r:notify-%d"] .row.notify')`, second)
	uxRun(t, ctx, `(() => { `+sel+`.scrollIntoView({block: 'center'}); const b = `+sel+`.getBoundingClientRect(); return {X: b.left, Y: b.top + b.height / 2, W: b.width}; })()`, &box)
	if err := touch(ctx, box.X+60, box.Y, box.X+240, box.Y, 10, 0); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "после смахивания вправо запись отложена", fmt.Sprintf(
		`!!document.querySelector('#sec-notify-soon [data-hl="r:notify-%d"]')`, second))

	// 7.11: «Не сейчас» убирает плашку и после перезагрузки она не
	// возвращается
	uxRun(t, ctx, `sema.offerApply(true); 1`, nil)
	uxPoll(t, ctx, "плашка видна", `(() => { const r = document.querySelector('.row.offer'); return !!r && r.getBoundingClientRect().height > 0; })()`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('.row.offer [data-action="$push_later"]').click()`, nil)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "«Не сейчас» убрало плашку", `(() => { const r = document.querySelector('.row.offer'); return !r || r.getBoundingClientRect().height === 0; })()`)
	if err := chromedp.Run(ctx, chromedp.Reload()); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, notifyScreen)
	var offerBack bool
	uxRun(t, ctx, `(() => { const r = document.querySelector('.row.offer'); return !!r && r.getBoundingClientRect().height > 0; })()`, &offerBack)
	if offerBack {
		t.Error("после перезагрузки плашка о пушах вернулась")
	}
	var cls float64
	uxRun(t, ctx, `window.__cls || 0`, &cls)
	if cls >= 0.01 {
		t.Errorf("сдвиг раскладки на «Уведомлениях» %.3f, ждали меньше 0,01", cls)
	}
}

// На компьютере «Позже» — меню сроков, а вариант откладывает запись.
func TestBrowserNotificationsLaterMenu(t *testing.T) {
	uxSkip(t)
	s, ids := notifyPhoneFixtures(t)
	ctx, done := navDesk(t, s)
	defer done()
	id := ids[0]
	row := fmt.Sprintf(`document.querySelector('[data-hl="r:notify-%d"]')`, id)
	if err := chromedp.Run(ctx, chromedp.Evaluate(row+`.querySelector('details.action-options > summary').click()`, nil)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "меню сроков открылось", row+`.querySelector('details.action-options[open] .dropdown button') !== null`)
	var options []string
	uxRun(t, ctx, `[...`+row+`.querySelectorAll('details.action-options .dropdown button')].map((b) => b.textContent.trim())`, &options)
	if len(options) != 3 || options[0] != "через час" {
		t.Errorf("варианты «Позже»: %v", options)
	}
	if err := chromedp.Run(ctx, chromedp.Evaluate(row+`.querySelector('details.action-options .dropdown button').click()`, nil)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "запись отложена", fmt.Sprintf(`!!document.querySelector('#sec-notify-soon [data-hl="r:notify-%d"]')`, id))

	// 7.14: новая запись, ждущая решения, озвучивается фразой
	if _, err := s.eng.Store().PutNotification(&store.Notification{Key: "ssh:77", Source: "core", Level: "warn",
		Title: "srv: команда ждёт подтверждения", Actions: []store.NotifyAction{{Kind: "core", Op: "approve_ssh", Label: "Выполнить"}}}); err != nil {
		t.Fatal(err)
	}
	uxRun(t, ctx, `htmx.trigger(document.getElementById('menu'), 'sema:menu'); 1`, nil)
	uxPoll(t, ctx, "диктор услышал новую запись", `/Ждут вас: \d+ запис\S*, новых 1/.test(document.getElementById('announce').textContent)`)
}
