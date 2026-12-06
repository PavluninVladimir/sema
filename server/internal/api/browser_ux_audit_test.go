package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Проверки аудита удобства 5 декабря 2026 (openspec/changes/ux-audit-fixes)
// в настоящем Chrome: касание, цели, шрифт, контраст, клавиатура, диктор.

func uxSkip(t *testing.T) {
	t.Helper()
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1 go test ./internal/api -run Browser -p 1")
	}
}

// uxFixtures — сервер с разговором, уведомлением и длинным списком.
func uxFixtures(t *testing.T) (*Server, int64) {
	t.Helper()
	s, st := testServer(t)
	chat, err := st.CreateChat("Разговор для проверки")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.AddChatMsg(chat, "user", "Что пришло сегодня?")
	_ = st.AddChatMsg(chat, "assistant", "Три письма: счёт, рассылка и ответ от поставщика.")
	for i := 0; i < 3; i++ {
		if _, err := st.PutNotification(&store.Notification{Key: fmt.Sprintf("проба:%d", i), Source: "core",
			Title: fmt.Sprintf("Проба %d: нужна кнопка", i), Level: "warn", Summary: "Что-то ждёт решения",
			Actions: []store.NotifyAction{{Kind: "done", Label: "Готово"}}}); err != nil {
			t.Fatal(err)
		}
	}
	return s, chat
}

func uxRun(t *testing.T, ctx context.Context, js string, out any) {
	t.Helper()
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, out)); err != nil {
		t.Fatalf("%v\n%s", err, js)
	}
}

func uxPoll(t *testing.T, ctx context.Context, what, js string) {
	t.Helper()
	var ok bool
	if err := chromedp.Run(ctx, chromedp.Poll(js, &ok, chromedp.WithPollingTimeout(10*time.Second))); err != nil || !ok {
		t.Fatalf("%s: не дождались (%v)", what, err)
	}
}

// touch — касание пальцем от точки до точки за шаги.
func touch(ctx context.Context, x0, y0, x1, y1 float64, steps int, hold time.Duration) error {
	return chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		p := func(x, y float64) []*input.TouchPoint { return []*input.TouchPoint{{X: x, Y: y}} }
		if err := input.DispatchTouchEvent(input.TouchStart, p(x0, y0)).Do(c); err != nil {
			return err
		}
		if hold > 0 {
			time.Sleep(hold)
		}
		for i := 1; i <= steps; i++ {
			x := x0 + (x1-x0)*float64(i)/float64(steps)
			y := y0 + (y1-y0)*float64(i)/float64(steps)
			if err := input.DispatchTouchEvent(input.TouchMove, p(x, y)).Do(c); err != nil {
				return err
			}
			time.Sleep(12 * time.Millisecond)
		}
		return input.DispatchTouchEvent(input.TouchEnd, []*input.TouchPoint{}).Do(c)
	}))
}

// 2.1: своя подложка нажатия у любой кнопки, серой вспышки WebKit нет;
// 2.4: пузырь выделяется, кнопка — нет; долгое касание строки открывает
// её «···».
func TestBrowserTouchFeelsNative(t *testing.T) {
	uxSkip(t)
	s, chat := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 3*time.Minute)
	karkasOpen(t, ctx, "notifications")

	var tap string
	uxRun(t, ctx, `getComputedStyle(document.documentElement).webkitTapHighlightColor`, &tap)
	if tap != "rgba(0, 0, 0, 0)" {
		t.Errorf("серая вспышка касания осталась: %q", tap)
	}
	// :active у главной кнопки — тень поверх, фон акцента не тронут
	var nodes []*cdp.Node
	if err := chromedp.Run(ctx, chromedp.Nodes(`#feed button.action`, &nodes, chromedp.ByQuery)); err != nil || len(nodes) == 0 {
		t.Fatalf("на «Уведомлениях» нет кнопки: %v", err)
	}
	var before, after string
	uxRun(t, ctx, `getComputedStyle(document.querySelector('#feed button.action')).boxShadow`, &before)
	if err := chromedp.Run(ctx, css.Enable(), chromedp.ActionFunc(func(c context.Context) error {
		return css.ForcePseudoState(nodes[0].NodeID, []string{"active"}).Do(c)
	})); err != nil {
		t.Fatal(err)
	}
	uxRun(t, ctx, `getComputedStyle(document.querySelector('#feed button.action')).boxShadow`, &after)
	if before == after || !strings.Contains(after, "inset") {
		t.Errorf("нажатая кнопка выглядит как ненажатая: %q → %q", before, after)
	}
	_ = chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		return css.ForcePseudoState(nodes[0].NodeID, nil).Do(c)
	}))

	// долгое касание строки открывает её меню, а не уводит на экран
	var at []float64
	uxRun(t, ctx, `(() => { const r = Array.from(document.querySelectorAll('#feed .row')).find((x) => x.querySelector('details.row-menu'));
	  if (!r) return []; r.id = r.id || 'ux-long'; r.setAttribute('data-ux', '1');
	  const b = r.getBoundingClientRect(); return [b.left + 40, b.top + b.height / 2]; })()`, &at)
	if len(at) != 2 {
		t.Fatal("на «Уведомлениях» нет строки с «···»")
	}
	if err := touch(ctx, at[0], at[1], at[0], at[1], 0, 650*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	var menuOpen bool
	uxRun(t, ctx, `!!document.querySelector('[data-ux] details.row-menu[open]') && document.getElementById('screen').dataset.screen === 'notifications'`, &menuOpen)
	if !menuOpen {
		t.Error("долгое касание строки не открыло её «···» (или увело с экрана)")
	}

	// выделение: пузырь — текст, кнопка — нет
	karkasOpen(t, ctx, fmt.Sprintf("chat:%d", chat))
	var sel []string
	uxRun(t, ctx, `[getComputedStyle(document.querySelector('.bubble .text')).userSelect, getComputedStyle(document.querySelector('button.send')).userSelect]`, &sel)
	if len(sel) != 2 || sel[0] == "none" || sel[1] != "none" {
		t.Errorf("выделение: пузырь %q (ждали не none), кнопка %q (ждали none)", sel[0], sel[1])
	}
}

// 2.5: свайп от левого края на экране сущности ведёт в её список, на
// верхнем экране без истории — открывает панель.
func TestBrowserEdgeSwipeGoesBack(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 3*time.Minute)
	karkasOpen(t, ctx, "settings:mail@проба")
	if err := touch(ctx, 4, 400, 220, 410, 8, 0); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "settings:mail")

	// свежая страница, экран без «‹» и без истории — панель, как раньше
	if err := chromedp.Run(ctx, chromedp.Navigate(srv.URL+"/#screen=ask")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "ask")
	var hasPanel bool
	uxRun(t, ctx, `!!document.getElementById('panel')`, &hasPanel)
	if err := touch(ctx, 4, 400, 220, 410, 8, 0); err != nil {
		t.Fatal(err)
	}
	if hasPanel {
		uxPoll(t, ctx, "панель по свайпу от края", `document.getElementById('panel').classList.contains('open-sheet')`)
	}
	var still string
	uxRun(t, ctx, `document.getElementById('screen').dataset.screen`, &still)
	if still != "ask" {
		t.Errorf("свайп на верхнем экране увёл на %q", still)
	}
}

// 2.6: переход экрана на телефоне идёт через View Transitions, при
// «уменьшить движение» — нет; без API переход не ломается.
func TestBrowserScreenTransitions(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	// какой класс въезда получил новый экран: ловится наблюдателем, потому
	// что после конца анимации класс снимается
	watch := `window.__enter = []; new MutationObserver((ms) => { for (const m of ms) { const c = m.target.className || '';
	  const k = (c.match(/enter-(forward|back)/) || [])[1]; if (k) window.__enter.push(k); } })
	  .observe(document.documentElement, { subtree: true, attributes: true, attributeFilter: ['class'] });`
	for _, c := range []struct {
		name   string
		reduce bool
		want   string
	}{{"обычный", false, "forward"}, {"уменьшить движение", true, ""}} {
		ctx := phoneChrome(t, srv.URL, 2*time.Minute)
		reduce := "no-preference"
		if c.reduce {
			reduce = "reduce"
		}
		if err := chromedp.Run(ctx,
			emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: reduce}}),
			chromedp.Navigate(srv.URL+"/?ux=vt#screen=notifications")); err != nil {
			t.Fatal(err)
		}
		waitScreen(t, ctx, "notifications")
		uxRun(t, ctx, watch+` openScreen('files'); true`, nil)
		waitScreen(t, ctx, "files")
		// экран живой сразу: щелчок в первые миллисекунды доходит до кнопки
		var hit string
		uxRun(t, ctx, `(() => { const h = document.querySelector('#screen h1'); const r = h.getBoundingClientRect();
		  const e = document.elementFromPoint(r.left + 4, r.top + r.height / 2); return e ? e.tagName : ''; })()`, &hit)
		if hit == "HTML" {
			t.Errorf("%s: сразу после перехода касание попадает в слой поверх страницы", c.name)
		}
		var got []string
		uxPoll(t, ctx, "въезд отработал", `!document.querySelector('#screen.enter-forward, #screen.enter-back')`)
		uxRun(t, ctx, `window.__enter`, &got)
		first := ""
		if len(got) > 0 {
			first = got[0]
		}
		if first != c.want {
			t.Errorf("%s: экран въехал %q, ждали %q", c.name, first, c.want)
		}
		if c.want != "" {
			// «назад» въезжает слева
			uxRun(t, ctx, `window.__enter = []; sema.navBack = true; openScreen('notifications'); true`, nil)
			waitScreen(t, ctx, "notifications")
			uxPoll(t, ctx, "въезд назад отработал", `!document.querySelector('#screen.enter-forward, #screen.enter-back')`)
			uxRun(t, ctx, `window.__enter`, &got)
			if len(got) == 0 || got[0] != "back" {
				t.Errorf("назад: экран въехал %v, ждали back", got)
			}
		}
	}
}

// 2.9: в приложении с экрана «Домой» картинка открывается поверх экрана,
// а не уводит в Safari.
func TestBrowserStandaloneFileStaysInApp(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 2*time.Minute)
	standalone := `const __mm = window.matchMedia.bind(window);
	  window.matchMedia = (q) => q.includes('display-mode: standalone') ? { matches: true, media: q, addEventListener() {}, removeEventListener() {} } : __mm(q);
	  window.__opened = 0; window.open = () => { window.__opened++; return null; };`
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(standalone).Do(c)
		return err
	}), chromedp.Navigate(srv.URL+"/?ux=standalone#screen=files")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "files")
	uxRun(t, ctx, `(() => { const a = document.createElement('a'); a.href = '/api/files/1'; a.target = '_blank'; a.id = 'ux-img';
	  a.innerHTML = '<img alt="проба" src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">'; document.getElementById('feed').appendChild(a); a.click(); return true; })()`, nil)
	var r []any
	uxRun(t, ctx, `[window.__opened, !!document.querySelector('dialog#file-view[open]'), location.hash]`, &r)
	if len(r) != 3 || r[0].(float64) != 0 || r[1] != true || !strings.Contains(r[2].(string), "files") {
		t.Errorf("картинка в приложении: окно браузера %v, просмотр поверх %v, адрес %v", r[0], r[1], r[2])
	}
}

// 3.1, 4.1, 4.2: на телефоне цели не меньше 44 (или с расширенной
// областью), шрифт не мельче 12, поля ввода от 16, зум разрешён.
func TestBrowserPhoneTargets(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 4*time.Minute)
	var viewport string
	uxRun(t, ctx, `document.querySelector('meta[name=viewport]').content`, &viewport)
	if strings.Contains(viewport, "user-scalable=no") || strings.Contains(viewport, "maximum-scale") {
		t.Errorf("зум запрещён: %s", viewport)
	}
	probe := `(() => {
	  const vis = (el) => { const r = el.getBoundingClientRect(); const st = getComputedStyle(el);
	    return r.width > 0 && r.height > 0 && st.visibility !== 'hidden' && st.display !== 'none' && !el.closest('[hidden], details:not([open]) > :not(summary)'); };
	  const area = (el) => { const r = el.getBoundingClientRect(); let h = r.height, w = r.width;
	    for (const pseudo of ['::before', '::after']) { const a = getComputedStyle(el, pseudo);
	      if (a.content !== 'none' && a.position === 'absolute') { h = Math.max(h, r.height - (parseFloat(a.top) || 0) - (parseFloat(a.bottom) || 0)); } }
	    return [w, h]; };
	  const small = [], tiny = [], fields = [];
	  document.querySelectorAll('#window button, #window a[href], #window summary, #window select, #window input:not([type=hidden]), #window [role=button], #window [role=switch], #window .field-toggle').forEach((el) => {
	    if (!vis(el) || el.closest('.menu-search, #menu, #tabbar')) return;
	    if (el.matches('input[type=checkbox], input[type=radio], input[type=file]') && getComputedStyle(el).opacity === '0') return;
	    if (el.matches('a') && el.closest('.text, .caption, .label, .hint, p')) return; // ссылка в тексте — цель строки
	    const [w, h] = area(el);
	    if (h < 43.5 && !el.matches('input[type=search], input[type=text], textarea')) small.push((el.className || el.tagName) + ' ' + Math.round(w) + '×' + Math.round(h) + ' «' + (el.textContent || el.getAttribute('aria-label') || '').trim().slice(0, 24) + '»');
	  });
	  document.querySelectorAll('#window input:not([type=hidden]):not([type=checkbox]):not([type=radio]), #window textarea, #window select').forEach((el) => {
	    if (vis(el) && parseFloat(getComputedStyle(el).fontSize) < 16) fields.push((el.name || el.className) + ' ' + getComputedStyle(el).fontSize);
	  });
	  const walker = document.createTreeWalker(document.getElementById('window'), NodeFilter.SHOW_TEXT);
	  while (walker.nextNode()) { const n = walker.currentNode; if (!n.textContent.trim()) continue;
	    const el = n.parentElement; if (!el || el.closest('svg') || !vis(el)) continue;
	    const fs = parseFloat(getComputedStyle(el).fontSize); if (fs < 12) tiny.push(el.className + ' ' + fs + 'px «' + n.textContent.trim().slice(0, 20) + '»'); }
	  return {small: [...new Set(small)], tiny: [...new Set(tiny)].slice(0, 12), fields};
	})()`
	type res struct {
		Small, Tiny, Fields []string
	}
	for _, screen := range []string{notifyScreen, "settings:mail~spam", watchScreen, "settings:mail@проба~folders"} {
		karkasOpen(t, ctx, screen)
		var r res
		uxRun(t, ctx, probe, &r)
		if len(r.Small) > 0 {
			t.Errorf("%s: цели меньше 44 на телефоне (%d):\n  %s", screen, len(r.Small), strings.Join(r.Small, "\n  "))
		}
		if len(r.Tiny) > 0 {
			t.Errorf("%s: текст мельче 12px:\n  %s", screen, strings.Join(r.Tiny, "\n  "))
		}
		if len(r.Fields) > 0 {
			t.Errorf("%s: поля мельче 16px (iOS приблизит страницу): %v", screen, r.Fields)
		}
	}
}

// 4.3, 4.4: в тёмной теме текст главной кнопки и выбранного чипа читается
// (≥ 4,5 : 1); 4.5: фразы набраны обычным шрифтом, а не моноширинным.
func TestBrowserDarkPrimaryContrast(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	for _, scheme := range []string{"dark", "light"} {
		ctx := phoneChrome(t, srv.URL, 2*time.Minute)
		if err := chromedp.Run(ctx, emulation.SetEmulatedMedia().WithFeatures(
			[]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}})); err != nil {
			t.Fatal(err)
		}
		karkasOpen(t, ctx, notifyScreen)
		var worst []string
		uxRun(t, ctx, `(() => {
		  const rgb = (s) => (s.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
		  const lum = (c) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); };
		    return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
		  const cr = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
		  const out = [];
		  document.querySelectorAll('button.action.primary, .chip.selected, .avatar, .item-icon.avatar, .tab .tab-count, .segment-count, .pill.ok').forEach((el) => {
		    const st = getComputedStyle(el); if (st.backgroundColor === 'rgba(0, 0, 0, 0)' && !el.matches('.pill')) return;
		    let bg = st.backgroundColor; if (bg === 'rgba(0, 0, 0, 0)') { let p = el.parentElement; while (p && getComputedStyle(p).backgroundColor === 'rgba(0, 0, 0, 0)') p = p.parentElement; bg = p ? getComputedStyle(p).backgroundColor : 'rgb(255,255,255)'; }
		    const v = cr(rgb(st.color), rgb(bg)); if (v < 4.5) out.push(el.className + ' ' + v.toFixed(2) + ' ' + st.color + ' на ' + bg);
		  });
		  return out; })()`, &worst)
		if len(worst) > 0 {
			t.Errorf("тема %s: текст ниже 4,5 : 1:\n  %s", scheme, strings.Join(worst, "\n  "))
		}
	}
}

func TestBrowserPhrasesNotMonospace(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 2*time.Minute)
	var mono []string
	for _, screen := range []string{notifyScreen, "health", "tasks", "files"} {
		karkasOpen(t, ctx, screen)
		uxRun(t, ctx, `Array.from(document.querySelectorAll('#screen .header .label, .row .meta, .meta-inline, .facts .value, .matter-meta, .step-header .result'))
		  .filter((el) => /Plex Mono|monospace/.test(getComputedStyle(el).fontFamily.split(',')[0]))
		  .map((el) => el.className + ' «' + el.textContent.trim().slice(0, 30) + '»')`, &mono)
		if len(mono) > 0 {
			t.Errorf("%s: фразы моноширинным: %v", screen, mono)
		}
	}
}

// 5.1–5.5, 5.7: клавиатура и диктор.
func TestBrowserKeyboardAndScreenReader(t *testing.T) {
	uxSkip(t)
	s, chat := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx, cancel := chromedp.NewContext(func() context.Context {
		alloc, c := chromedp.NewExecAllocator(context.Background(),
			append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", "new"))...)
		t.Cleanup(c)
		return alloc
	}())
	defer cancel()
	ctx, cancelTime := context.WithTimeout(ctx, 4*time.Minute)
	defer cancelTime()
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1280, 800), chromedp.Navigate(srv.URL+"/#screen=settings")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "settings")

	// 5.1 первый Tab — «К содержимому», Enter переносит фокус в экран
	var first, after string
	if err := chromedp.Run(ctx, chromedp.KeyEvent("\t")); err != nil {
		t.Fatal(err)
	}
	uxRun(t, ctx, `document.activeElement.className + '|' + document.activeElement.textContent`, &first)
	if !strings.HasPrefix(first, "skip-link|К содержимому") {
		t.Errorf("первый Tab попал в %q, а не в «К содержимому»", first)
	}
	if err := chromedp.Run(ctx, chromedp.KeyEvent("\r")); err != nil {
		t.Fatal(err)
	}
	uxRun(t, ctx, `document.activeElement.closest('#screen') ? 'в экране' : document.activeElement.outerHTML.slice(0, 80)`, &after)
	if after != "в экране" {
		t.Errorf("Enter на «К содержимому» оставил фокус в %q", after)
	}

	// 5.3 уровни заголовков без пропусков на экранах ядра
	for _, screen := range coreScreens {
		karkasOpen(t, ctx, canonSentAddr(screen))
		var levels []int
		uxRun(t, ctx, `Array.from(document.querySelectorAll('#screen h1, #screen h2, #screen h3, #screen h4, #screen [role=heading]'))
		  .filter((h) => h.getClientRects().length || h.closest('details'))
		  .map((h) => h.getAttribute('aria-level') ? +h.getAttribute('aria-level') : +h.tagName.slice(1))`, &levels)
		prev := 0
		for i, l := range levels {
			if (i == 0 && l != 1) || l > prev+1 {
				t.Errorf("%s: заголовки %v — прыжок к уровню %d", screen, levels, l)
				break
			}
			prev = l
		}
	}

	// 5.2 лента — журнал для диктора; 5.4 подписи; 5.5 скрепка с клавиатуры
	karkasOpen(t, ctx, fmt.Sprintf("chat:%d", chat))
	var a11y map[string]any
	uxRun(t, ctx, `(() => { const f = document.getElementById('feed'); const clip = document.querySelector('[data-clip]');
	  let clicked = 0; if (clip) { const file = clip.querySelector('input[type=file]'); file.click = () => { clicked++; };
	    clip.focus(); clip.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true})); }
	  return { role: f.getAttribute('role'), live: f.getAttribute('aria-live'), input: (document.getElementById('input') || {}).getAttribute?.('aria-label') || '',
	    clip: clip ? clip.getAttribute('tabindex') + '|' + clip.getAttribute('role') : '', clicked,
	    announce: !!document.getElementById('announce') && document.getElementById('announce').getAttribute('role') }; })()`, &a11y)
	if a11y["role"] != "log" || a11y["live"] != "polite" {
		t.Errorf("лента переписки не журнал для диктора: %v", a11y)
	}
	if a11y["input"] == "" {
		t.Error("у поля чата нет подписи")
	}
	if a11y["clip"] != "" && (a11y["clip"] != "0|button" || a11y["clicked"].(float64) != 1) {
		t.Errorf("скрепка не открывается с клавиатуры: %v", a11y)
	}
	if a11y["announce"] != "status" {
		t.Errorf("нет живой области #announce: %v", a11y)
	}

	// счётчик «ждут вас» вырос — фраза в живой области
	if _, err := s.eng.Store().PutNotification(&store.Notification{Key: "проба:новое", Source: "core", Title: "Проба: новое", Level: "alert"}); err != nil {
		t.Fatal(err)
	}
	uxRun(t, ctx, `htmx.trigger(document.getElementById('menu'), 'sema:menu'), true`, nil)
	uxPoll(t, ctx, "фраза о новых записях в #announce", `/Ждут вас: \d+ запис/.test(document.getElementById('announce').textContent)`)
}

// 5.7: на телефоне фокус на последней строке длинного списка не закрыт
// нижней полосой.
func TestBrowserFocusNotUnderTabbar(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 2*time.Minute)
	karkasOpen(t, ctx, "settings:models~list")
	var hidden string
	uxRun(t, ctx, `(() => { const all = Array.from(document.querySelectorAll('#feed button, #feed a[href], #feed [tabindex="0"]')).filter((e) => e.getClientRects().length);
	  const last = all[all.length - 1]; if (!last) return '';
	  last.focus(); const bar = document.getElementById('tabbar'); const r = last.getBoundingClientRect();
	  const top = bar ? bar.getBoundingClientRect().top : innerHeight; return r.bottom > top + 1 ? (last.textContent.trim().slice(0, 30) + ' ' + r.bottom + ' > ' + top) : ''; })()`, &hidden)
	if hidden != "" {
		t.Errorf("фокус ушёл под нижнюю полосу: %s", hidden)
	}
}

// 12.6: в шторке меню на телефоне пункт, к которому подвели прокруткой,
// виден целиком: не под приклеенным полем поиска и не под полосой вкладок,
// которая лежит поверх низа шторки. С «Календарём» меню стало длиннее, и
// нажатие в «Почту» уходило в поле поиска, а в «Скрипты» — во вкладку.
func TestBrowserPhoneMenuItemsNotUnderStickyParts(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 2*time.Minute)
	if err := chromedp.Run(ctx, chromedp.Click(`#tabbar button[data-panel="menu"]`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	// шторка въезжает 160 мс: меряем, когда она встала
	uxPoll(t, ctx, "шторка меню", `(() => { const m = document.getElementById('menu');
	  return m.classList.contains('open-sheet') && m.getAnimations().length === 0; })()`)
	var covered []string
	uxRun(t, ctx, `(() => { const m = document.getElementById('menu'); const out = [];
	  m.querySelectorAll('.item').forEach((el) => {
	    if (!el.getClientRects().length || el.closest('details:not([open]) > :not(summary)')) return;
	    el.scrollIntoView({ block: 'nearest' });
	    const r = el.getBoundingClientRect(); const x = r.left + r.width / 2;
	    for (const y of [r.top + 2, r.bottom - 2]) {
	      const at = document.elementFromPoint(x, y);
	      if (!at || !el.contains(at)) { out.push('«' + el.textContent.trim().replace(/\s+/g, ' ').slice(0, 20) + '» под ' + (at ? (at.id || at.className.baseVal || at.className || at.tagName) : 'ничем')); break; }
	    }
	  });
	  return out; })()`, &covered)
	if len(covered) > 0 {
		t.Errorf("пункты меню после прокрутки к ним закрыты: %s", strings.Join(covered, "; "))
	}
}

// 3.2: на компьютере ничего меньше 24×24 (WCAG 2.2, 2.5.8).
func TestBrowserDesktopTargets(t *testing.T) {
	uxSkip(t)
	s, _ := uxFixtures(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", "new"))...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancelTime := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelTime()
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1280, 800), chromedp.Navigate(srv.URL+"/#screen=notifications")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, notifyScreen)
	for _, screen := range []string{notifyScreen, "settings:mail~spam", watchScreen, "settings:mail@проба~folders"} {
		karkasOpen(t, ctx, screen)
		var small []string
		uxRun(t, ctx, `(() => { const out = [];
		  document.querySelectorAll('#window button, #window a[href], #window summary, #window select, #window input:not([type=hidden]), #window [role=button], #window [role=switch]').forEach((el) => {
		    const r = el.getBoundingClientRect(); const st = getComputedStyle(el);
		    if (!r.width || !r.height || st.visibility === 'hidden' || (el.matches('input[type=checkbox], input[type=file]') && st.opacity === '0')) return;
		    if (el.matches('a') && el.closest('.text, .caption, .label, .hint, p')) return;
		    if (r.width < 23.5 || r.height < 23.5) out.push((el.className || el.tagName) + ' ' + Math.round(r.width) + '×' + Math.round(r.height));
		  }); return [...new Set(out)]; })()`, &small)
		if len(small) > 0 {
			t.Errorf("%s: цели меньше 24×24: %v", screen, small)
		}
	}
}
