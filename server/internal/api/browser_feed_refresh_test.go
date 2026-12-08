package api

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PavluninVladimir/sema/server/internal/store"
	"github.com/chromedp/chromedp"
)

// Перечитывание экрана не двигает ленту. До 8 декабря 2026 «Почта» после
// обновления уезжала вверх на несколько строк: на время подмены Chrome
// сам сдвигал прокрутку (привязка прокрутки, scroll anchoring), слушатель
// прокрутки принимал этот сдвиг за палец человека, и клиент возвращал
// ленту уже не туда. Под пальцем оказывалось другое письмо — «всё пляшет».
// Обновление приходит само (провод, опрос, потягивание), и человек видит
// рывок без всякого своего действия.
func TestBrowserRefreshKeepsFeedPlace(t *testing.T) {
	serversBrowserOnly(t)
	s, st := testServer(t)
	subjects := []string{"Счёт за услуги связи за ноябрь", "Ваш заказ передан в доставку", "Re: сроки поставки оборудования",
		"Скидки недели — только до воскресенья", "Напоминание о записи к врачу", "Новый вход в аккаунт", "Отчёт по проекту за неделю",
		"Приглашение на встречу во вторник", "Квитанция об оплате", "Рассылка: новости технологий"}
	for i, sub := range subjects {
		status := store.StatusInboxOK
		if i%3 == 0 {
			status = store.StatusPending // разбор спама — раздел над письмами от людей
		}
		m := &store.Message{MessageID: fmt.Sprintf("<lenta-%d@т>", i), Subject: sub,
			FromAddr: fmt.Sprintf("sender%d@пример.рф", i), FromName: fmt.Sprintf("Отправитель %d", i),
			Date: time.Now().Add(-time.Duration(i) * time.Hour), Status: status, Confidence: 0.8,
			Account: "проба", Snippet: "Здравствуйте! " + sub + ". Подробности во вложении."}
		if err := st.InsertMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 3*time.Minute)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`location.hash = '#screen=inbox'`, nil)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "inbox")
	mxPoll(t, ctx, "лента длиннее окна", `(() => { const л = document.getElementById('feed'); return л.scrollHeight > л.clientHeight * 1.5; })()`)

	// где лента и какая строка первой видна у верхнего края
	const place = `(() => { const л = document.getElementById('feed'); const верх = л.getBoundingClientRect().top;
	  const строка = [...л.querySelectorAll('[data-hl]')].find((э) => э.getBoundingClientRect().top >= верх);
	  return { прокрутка: Math.round(л.scrollTop), строка: строка ? строка.dataset.hl : '', y: строка ? Math.round(строка.getBoundingClientRect().top) : 0 }; })()`
	type feedPlace struct {
		Прокрутка int    `json:"прокрутка"`
		Строка    string `json:"строка"`
		Y         int    `json:"y"`
	}
	for раз := 1; раз <= 3; раз++ {
		var до, после feedPlace
		if err := chromedp.Run(ctx,
			chromedp.Evaluate(`(() => { const л = document.getElementById('feed'); л.scrollTop = Math.round((л.scrollHeight - л.clientHeight) / 2); return true; })()`, nil)); err != nil {
			t.Fatal(err)
		}
		// прокрутка улеглась: клиент запомнил её по событию прокрутки
		mxPoll(t, ctx, "прокрутка запомнена", `(() => { const л = document.getElementById('feed'); return л.scrollTop > 0; })()`)
		time.Sleep(100 * time.Millisecond)
		if err := chromedp.Run(ctx, chromedp.Evaluate(place, &до)); err != nil {
			t.Fatal(err)
		}
		// то же событие, которым экран перечитывают провод, опрос и потягивание
		if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__перечитан = false;
		  document.body.addEventListener('htmx:after:swap', () => { requestAnimationFrame(() => requestAnimationFrame(() => { window.__перечитан = true; })); }, { once: true });
		  htmx.trigger(document.getElementById('screen'), 'sema:refresh'); true`, nil)); err != nil {
			t.Fatal(err)
		}
		mxPoll(t, ctx, "экран перечитан", `window.__перечитан === true`)
		if err := chromedp.Run(ctx, chromedp.Evaluate(place, &после)); err != nil {
			t.Fatal(err)
		}
		if после.Прокрутка != до.Прокрутка || после.Строка != до.Строка || после.Y != до.Y {
			t.Fatalf("обновление №%d сдвинуло ленту: было %+v, стало %+v", раз, до, после)
		}
	}
}
