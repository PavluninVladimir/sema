package api

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Раскрытие ленивой части не уводит ленту наверх. 8 декабря 2026 с iPhone:
// «когда что-то разворачиваешь, тебя скролит наверх и приходится
// спускаться». Тело ленивой части, приехав, возвращало ленту на прокрутку,
// запомненную при последнем перечитывании экрана: для частей, которые
// экран перезапрашивает после подмены, это правильно, а раскрытие
// человеком случается позже, когда та прокрутка давно устарела. Экран же
// перечитывается сам (провод, опрос) и чаще всего — пока человек наверху.
func TestBrowserExpandKeepsPlace(t *testing.T) {
	serversBrowserOnly(t)
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 3*time.Minute)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`location.hash = '#screen=health'`, nil)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "health")
	const part = `#feed details.fragment[data-fragment="health-slow"]`
	mxPoll(t, ctx, "ленивая часть на месте и свёрнута", `(() => { const ч = document.querySelector('`+part+`'); return !!ч && !ч.open; })()`)

	// экран перечитан, пока лента наверху: так бывает от провода и опроса
	if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__перечитан = false;
	  document.getElementById('feed').scrollTop = 0;
	  document.body.addEventListener('htmx:after:swap', () => { requestAnimationFrame(() => requestAnimationFrame(() => { window.__перечитан = true; })); }, { once: true });
	  htmx.trigger(document.getElementById('screen'), 'sema:refresh'); true`, nil)); err != nil {
		t.Fatal(err)
	}
	mxPoll(t, ctx, "экран перечитан", `window.__перечитан === true`)

	// человек спустился к части
	type place struct {
		Прокрутка int `json:"прокрутка"`
		Y         int `json:"y"`
	}
	const where = `(() => { const л = document.getElementById('feed'); const з = document.querySelector('` + part + ` > summary');
	  return { прокрутка: Math.round(л.scrollTop), y: Math.round(з.getBoundingClientRect().top) }; })()`
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector('`+part+` > summary').scrollIntoView({ block: 'center' }); true`, nil)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	var до, после place
	if err := chromedp.Run(ctx, chromedp.Evaluate(where, &до)); err != nil {
		t.Fatal(err)
	}
	if до.Прокрутка < 100 {
		t.Fatalf("«Здоровье» слишком короткое, части не нужно спускаться: %+v", до)
	}

	// раскрыл — тело приехало
	if err := chromedp.Run(ctx, chromedp.Click(part+` > summary`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	mxPoll(t, ctx, "тело части приехало", `(() => { const ч = document.querySelector('`+part+`'); return ч.open && !ч.querySelector('.fragment-loading'); })()`)
	// два кадра: возврат прокрутки после подмены уже случился бы
	if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__кадры = false; requestAnimationFrame(() => requestAnimationFrame(() => { window.__кадры = true; })); true`, nil)); err != nil {
		t.Fatal(err)
	}
	mxPoll(t, ctx, "два кадра после тела", `window.__кадры === true`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(where, &после)); err != nil {
		t.Fatal(err)
	}
	if d := после.Y - до.Y; d < -2 || d > 2 || после.Прокрутка < до.Прокрутка-2 {
		t.Fatalf("раскрытие увело ленту: было %+v, стало %+v", до, после)
	}
}
