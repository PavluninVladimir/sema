package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// Навигация по аудиту удобства 5 декабря 2026 (ux-audit-fixes, группа 6)
// в настоящем Chrome на 1280×800.

func navDesk(t *testing.T, s *Server) (context.Context, func()) {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", "new"))...)
	ctx, cancel := chromedp.NewContext(alloc)
	ctx, cancelTime := context.WithTimeout(ctx, 3*time.Minute)
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1280, 800), chromedp.Navigate(srv.URL+"/#screen=notifications")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, notifyScreen)
	return ctx, func() { cancelTime(); cancel(); cancelAlloc(); srv.Close() }
}

// 6.1: при восемнадцати чатах «Настройки» видны без прокрутки меню, а
// остальные чаты — за «Все чаты · N».
// 6.2: «Почта» открывается одним нажатием на имя узла.
func TestBrowserMenuFitsAndMailInOneClick(t *testing.T) {
	uxSkip(t)
	s, st := testServer(t)
	for i := 0; i < 18; i++ {
		id, err := st.CreateChat(fmt.Sprintf("Разговор %02d", i))
		if err != nil {
			t.Fatal(err)
		}
		_ = st.AddChatMsg(id, "user", "привет")
	}
	ctx, done := navDesk(t, s)
	defer done()
	var pos struct {
		Settings float64 `json:"settings"`
		Menu     float64 `json:"menu"`
		All      bool    `json:"all"`
		Chats    int     `json:"chats"`
	}
	uxRun(t, ctx, `(() => { const m = document.getElementById('menu'); m.scrollTop = 0;
	  const s = m.querySelector('.item[hx-get="/ui?screen=settings"]');
	  return { settings: s ? s.getBoundingClientRect().bottom : 9999, menu: m.getBoundingClientRect().bottom,
	    all: !!m.querySelector('.item[hx-get="/ui?screen=chats"]'),
	    chats: m.querySelectorAll('.item[hx-get^="/ui?screen=chat:"]').length }; })()`, &pos)
	if pos.Settings > pos.Menu || pos.Settings > 800 {
		t.Errorf("«Настройки» ниже первого экрана меню: низ %.0f при меню до %.0f", pos.Settings, pos.Menu)
	}
	if !pos.All || pos.Chats > 7 {
		t.Errorf("в меню %d чатов, «Все чаты» есть=%v", pos.Chats, pos.All)
	}
	// «Все чаты · N» ведёт на список всех разговоров
	if err := chromedp.Run(ctx, chromedp.Click(`#menu .item[hx-get="/ui?screen=chats"]`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, allChatsScreen)
	var rows int
	uxRun(t, ctx, `document.querySelectorAll('#feed .row[data-goto^="chat:"]').length`, &rows)
	if rows < 18 {
		t.Errorf("на «Все чаты» %d разговоров, ждали все 19", rows)
	}
	// «Почта»: имя узла — переход, одним нажатием
	if err := chromedp.Run(ctx, chromedp.Click(`#menu-inbox > summary .item-go`, chromedp.ByQuery)); err != nil {
		t.Fatalf("нажать «Почта»: %v", err)
	}
	waitScreen(t, ctx, "inbox@проба")
}

// 6.6: «Сессии» памяти — вкладка экрана «Память», видна сразу.
func TestBrowserMemorySessionsIsATab(t *testing.T) {
	uxSkip(t)
	s, _ := testServer(t)
	ctx, done := navDesk(t, s)
	defer done()
	karkasOpen(t, ctx, "memory")
	var shown bool
	uxRun(t, ctx, `(() => { const a = [...document.querySelectorAll('.subtabs-bar a.segment')].find((x) => x.textContent.trim() === 'Сессии');
	  if (!a) return false; const r = a.getBoundingClientRect(); return r.width > 0 && !a.closest('details'); })()`, &shown)
	if !shown {
		t.Fatal("на «Памяти» нет видимой вкладки «Сессии»")
	}
	if err := chromedp.Run(ctx, chromedp.Click(`//div[contains(@class,'subtabs-bar')]//a[contains(@class,'segment')][normalize-space(.)='Сессии']`)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "memory:sessions")
	var sel string
	uxRun(t, ctx, `(document.querySelector('.subtabs-bar a.segment.selected') || {}).textContent || ''`, &sel)
	if strings.TrimSpace(sel) != "Сессии" {
		t.Errorf("на экране сессий выбрана вкладка %q", sel)
	}
}

// 6.7: ⌘K и «/» открывают общий поиск; «папки», Enter — настройка папок
// ящика с подсветкой; Escape закрывает и возвращает фокус.
func TestBrowserJumpSearch(t *testing.T) {
	uxSkip(t)
	s, _ := testServer(t)
	ctx, done := navDesk(t, s)
	defer done()
	karkasOpen(t, ctx, "files")
	// фокус на кнопке экрана — туда он должен вернуться
	var focused bool
	uxRun(t, ctx, `(() => { const b = [...document.querySelectorAll('#screen button, #screen a[href], #menu button.item')].find((x) => x.offsetParent !== null);
	  if (b) { b.setAttribute('data-was-focused', '1'); b.focus(); } return document.activeElement === b; })()`, &focused)
	if !focused {
		t.Fatal("не нашлось видимой кнопки для фокуса")
	}
	if err := chromedp.Run(ctx, chromedp.KeyEvent("k", chromedp.KeyModifiers(input.ModifierMeta))); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "окно поиска открылось по ⌘K", `!!document.querySelector('dialog#jump[open]') && document.activeElement === document.querySelector('#jump .jump-input')`)
	if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.Escape)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "Escape закрыл окно и вернул фокус", `!document.querySelector('dialog#jump[open]') && document.activeElement && document.activeElement.getAttribute('data-was-focused') === '1'`)
	// «/» вне поля ввода
	uxRun(t, ctx, `document.activeElement && document.activeElement.blur(); 1`, nil)
	if err := chromedp.Run(ctx, chromedp.KeyEvent("/")); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "окно поиска открылось по «/»", `!!document.querySelector('dialog#jump[open]')`)
	if err := chromedp.Run(ctx, chromedp.SendKeys(`#jump .jump-input`, "папки", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "нашлись строки", `document.querySelectorAll('#jump li[role=option]').length > 0`)
	var first string
	uxRun(t, ctx, `[...document.querySelectorAll('#jump li[role=option]')].map((li) => li.textContent).join(' | ')`, &first)
	if !strings.Contains(first, "Папки") && !strings.Contains(first, "папк") {
		t.Errorf("по «папки» нашлось не то: %s", first)
	}
	// стрелка вниз и обратно — выбранная строка ходит
	if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.ArrowDown), chromedp.KeyEvent(kb.ArrowUp)); err != nil {
		t.Fatal(err)
	}
	var sel int
	uxRun(t, ctx, `[...document.querySelectorAll('#jump li[role=option]')].findIndex((li) => li.getAttribute('aria-selected') === 'true')`, &sel)
	if sel != 0 {
		t.Errorf("после ↓↑ выбрана строка %d, ждали 0", sel)
	}
	// выбрать строку настройки папок ящика и открыть Enter
	uxRun(t, ctx, `(() => { const lis = [...document.querySelectorAll('#jump li[role=option]')];
	  const i = lis.findIndex((li) => /Почта/.test(li.textContent) && /пап/i.test(li.textContent)); return i; })()`, &sel)
	if sel < 0 {
		t.Fatalf("среди найденного нет папок почты: %s", first)
	}
	for i := 0; i < sel; i++ {
		_ = chromedp.Run(ctx, chromedp.KeyEvent(kb.ArrowDown))
	}
	if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.Enter)); err != nil {
		t.Fatal(err)
	}
	uxPoll(t, ctx, "открылся экран почтовых настроек", `!document.querySelector('dialog#jump[open]') && /^settings:mail/.test(document.getElementById('screen').getAttribute('data-screen'))`)
}
