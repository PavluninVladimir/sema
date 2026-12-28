package api

import (
	"context"
	"math"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Меню не прыгает при переходе между разговорами. Запись экрана
// 16 сентября 2026: открыл разговор из другой группы — узел «Чаты» или
// прежняя группа сворачивались, и всё меню ниже уезжало на полэкрана.
// Теперь группы раскрыты всегда, и «Почта» стоит на месте. Свёрнутую рукой
// группу следующий переход не разворачивает: это решение человека.
func TestBrowserChatsMenuDoesNotJump(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: запуск SEMA_BROWSER=1 go test ./internal/api -run Браузер")
	}
	s, st := testServer(t)
	главный := primaryChatForChromeTest(t, s)
	мила, _ := st.CreateChat("Telegram · Мила")
	_ = st.AddChatMsg(мила, "peer", "привет")
	семья, _ := st.CreateChat("MAX · Семья")
	_ = st.AddChatMsg(семья, "peer", "ужин в семь")
	свой, _ := st.CreateChat("Про отпуск")
	_ = st.AddChatMsg(свой, "user", "поедем")

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromeOptions(), chromedp.Flag("headless", "new"))...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancelTime := context.WithTimeout(ctx, 90*time.Second)
	defer cancelTime()

	addr := func(n int64) string { return "chat:" + strconv.FormatInt(n, 10) }
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1290, 900),
		chromedp.Navigate(srv.URL+"/#screen="+addr(мила))); err != nil {
		if strings.Contains(err.Error(), "executable") || strings.Contains(err.Error(), "not found") {
			t.Skipf("Chrome не найден: %v", err)
		}
		t.Fatalf("открыть: %v", err)
	}
	waitScreen(t, ctx, addr(мила))
	_ = chromedp.Run(ctx, chromedp.Sleep(400*time.Millisecond))

	гдеПочта := func() float64 {
		var y float64
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
			const п = document.querySelector('#menu [hx-get="/ui?screen=inbox"], #menu #menu-inbox > summary');
			return п ? п.getBoundingClientRect().top : -1;
		})()`, &y)); err != nil {
			t.Fatal(err)
		}
		return y
	}
	нажать := func(n int64) {
		t.Helper()
		if err := chromedp.Run(ctx,
			chromedp.Click(`//aside[@id='menu']//*[@hx-get='/ui?screen=`+addr(n)+`']`, chromedp.BySearch),
		); err != nil {
			t.Fatalf("нажать разговор %d: %v", n, err)
		}
		waitScreen(t, ctx, addr(n))
		_ = chromedp.Run(ctx, chromedp.Sleep(400*time.Millisecond))
	}

	before := гдеПочта()
	if before < 0 {
		t.Fatal("пункта «Почта» в меню не нашлось")
	}
	// переходы между группами: Telegram → MAX → свои → главный
	for _, n := range []int64{семья, свой, главный, мила} {
		нажать(n)
		if after := гдеПочта(); math.Abs(after-before) > 1 {
			t.Errorf("после перехода в %s меню сдвинулось: «Почта» была на %.0f, стала на %.0f", addr(n), before, after)
		}
	}

	// человек свернул группу MAX — переход в другой разговор её не разворачивает
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const у = document.getElementById('menu-чаты:MAX'); if (у) у.open = false; return !!у;
	})()`, nil)); err != nil {
		t.Fatal(err)
	}
	_ = chromedp.Run(ctx, chromedp.Sleep(200*time.Millisecond))
	нажать(свой)
	var открыта bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => { const у = document.getElementById('menu-чаты:MAX'); return !!(у && у.open); })()`, &открыта)); err != nil {
		t.Fatal(err)
	}
	if открыта {
		t.Error("свёрнутая рукой группа MAX развернулась от перехода в другой разговор")
	}
}

// «Плюс» в панели «Чаты» заводит и открывает чат, сохраняя раскрытый список.
func TestBrowserPlusCreatesNewChat(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: запуск SEMA_BROWSER=1 go test ./internal/api -run Браузер")
	}
	s, st := testServer(t)
	главный := primaryChatForChromeTest(t, s)
	before, _ := st.Chats()

	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromeOptions(), chromedp.Flag("headless", "new"))...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancelTime := context.WithTimeout(ctx, 60*time.Second)
	defer cancelTime()

	addr := "chat:" + strconv.FormatInt(главный, 10)
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1290, 900),
		chromedp.Navigate(srv.URL+"/#screen="+addr)); err != nil {
		if strings.Contains(err.Error(), "executable") || strings.Contains(err.Error(), "not found") {
			t.Skipf("Chrome не найден: %v", err)
		}
		t.Fatalf("открыть: %v", err)
	}
	waitScreen(t, ctx, addr)
	const group = `#desk-context details[data-desk-context-key="чаты:Мои чаты"]`
	const add = `#desk-context .desk-context-header button[aria-label="Новый чат"]`
	mailPoll(t, ctx, "панель чатов доступна", `document.querySelector(`+jsString(add)+`)?.getClientRects().length > 0`)
	var open bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`!!document.querySelector(`+jsString(group)+`)?.open`, &open)); err != nil {
		t.Fatal(err)
	}
	if !open {
		mailClick(t, ctx, group+" > summary")
	}
	mailClick(t, ctx, add)
	mailPoll(t, ctx, "открыт новый чат", `screenNow().startsWith('chat:') && screenNow() !== `+jsString(addr))

	after, _ := st.Chats()
	if len(after) != len(before)+1 {
		t.Fatalf("плюс не завёл чат: было %d, стало %d", len(before), len(after))
	}
	mailPoll(t, ctx, "новый чат в раскрытых «Моих чатах»", `(() => {
		const group = document.querySelector(`+jsString(group)+`);
		return group?.open && [...group.querySelectorAll('a[href]')].some(item => decodeURIComponent(item.hash) === '#screen=' + screenNow());
	})()`)
}

func primaryChatForChromeTest(t *testing.T, s *Server) int64 {
	t.Helper()
	doc, err := s.buildScreen("ask", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(doc.Active, "chat:"), 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("основной разговор не открылся: %q", doc.Active)
	}
	return id
}
