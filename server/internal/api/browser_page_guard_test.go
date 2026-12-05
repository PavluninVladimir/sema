package api

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Политика страницы в настоящем Chrome: экраны ядра, меню, поиск по
// разделам и поле чата работают, а нарушений политики нет ни одного
// (ux-audit-fixes 1.2, 1.3). Заодно — Enter при наборе через IME не
// отправляет (5.6).
func TestBrowserPagePolicyNoViolations(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: запуск SEMA_BROWSER=1 go test ./internal/api -run Браузер")
	}
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", "new"))...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(alloc)
	defer cancel()
	ctx, cancelTime := context.WithTimeout(ctx, 180*time.Second)
	defer cancelTime()

	var exceptions []string
	chromedp.ListenTarget(ctx, func(ev any) {
		if e, ok := ev.(*runtime.EventExceptionThrown); ok {
			exceptions = append(exceptions, e.ExceptionDetails.Error())
		}
	})
	watch := `let __fs = null; Object.defineProperty(window, 'semaFirstScreen', { configurable: true,
	  get() { return __fs; }, set(v) { if (v) window.__firstSeen = true; __fs = v; } });
	window.__csp = []; document.addEventListener('securitypolicyviolation', (e) => {
	  window.__csp.push(e.effectiveDirective + ' ← ' + (e.blockedURI || 'встроенное') + ' @ ' + (e.sourceFile || '') + ':' + e.lineNumber);
	});`
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(watch).Do(c)
		return err
	}), chromedp.Navigate(srv.URL+"/#screen=notifications")); err != nil {
		t.Fatalf("открыть страницу: %v", err)
	}
	wait := func(screen string) {
		t.Helper()
		var ok bool
		if err := chromedp.Run(ctx, chromedp.Poll(
			`(() => { const s = document.getElementById('screen'); return !!s && s.dataset.screen === `+jsString(screen)+` && !document.querySelector('.htmx-request'); })()`,
			&ok, chromedp.WithPollingTimeout(15*time.Second))); err != nil || !ok {
			t.Fatalf("экран %q не нарисовался: %v", screen, err)
		}
	}
	wait("notifications")
	// встроенный скрипт первого экрана выполнился — его пустил отпечаток
	var firstScreen bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`!!window.__firstSeen`, &firstScreen)); err != nil || !firstScreen {
		t.Errorf("встроенный скрипт index.html не выполнился — отпечаток в политике не тот: %v", err)
	}
	for _, sc := range coreScreens {
		if err := chromedp.Run(ctx, chromedp.Evaluate(`location.hash = '#screen=`+sc+`'`, nil)); err != nil {
			t.Fatal(err)
		}
		wait(canonSentAddr(sc))
	}

	// поиск по разделам — бывший oninput: «ничего не нашлось» появляется;
	// событие ввода настоящее (как от клавиатуры), значение — скриптом
	var nothing, cleared bool
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`(() => { const i = document.querySelector('#menu-search'); i.value = 'щщщщ'; i.dispatchEvent(new Event('input', {bubbles: true})); })()`, nil),
		chromedp.Poll(`document.getElementById('menu').classList.contains('menu-empty')`, &nothing, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil || !nothing {
		t.Errorf("поиск по разделам не отозвался на ввод: %v", err)
	}
	// «Стереть» — бывший onclick
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(`document.querySelector('.menu-search .clear').click()`, nil),
		chromedp.Poll(`document.querySelector('#menu-search').value === '' && !document.getElementById('menu').classList.contains('menu-empty')`, &cleared, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil || !cleared {
		t.Errorf("«Стереть» не очистил поиск: %v", err)
	}
	// раздел меню сворачивается — бывший onclick sema.menuSection
	var folded bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
	  const b = document.querySelector('#menu button.group.collapsible'); if (!b) return true;
	  const was = b.getAttribute('aria-expanded'); b.click(); const now = b.getAttribute('aria-expanded'); b.click();
	  return was !== now; })()`, &folded)); err != nil || !folded {
		t.Errorf("раздел меню не свернулся: %v", err)
	}

	// поле чата: рост и Enter — бывшие oninput/onkeydown; при IME Enter не
	// отправляет
	if err := chromedp.Run(ctx, chromedp.Evaluate(`location.hash = '#screen=ask'`, nil)); err != nil {
		t.Fatal(err)
	}
	wait("ask")
	var sent []int
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
	  const f = document.querySelector('textarea[data-composer]'); if (!f) return [-1, -1];
	  let n = 0; f.form.requestSubmit = () => { n++; };
	  f.value = 'нихао'; f.dispatchEvent(new Event('input', {bubbles: true}));
	  f.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', isComposing: true, bubbles: true, cancelable: true}));
	  const composing = n;
	  f.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
	  return [composing, n];
	})()`, &sent)); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0] != 0 || sent[1] != 1 {
		t.Errorf("Enter в поле чата: при наборе через IME отправок %v (ждали 0), обычный Enter — %v (ждали 1)", sent[0], sent[1])
	}

	var violations []string
	if err := chromedp.Run(ctx, chromedp.Evaluate(`window.__csp || []`, &violations)); err != nil {
		t.Fatal(err)
	}
	if len(violations) > 0 {
		t.Errorf("нарушения политики страницы:\n%s", strings.Join(violations, "\n"))
	}
	if len(exceptions) > 0 {
		t.Errorf("исключения в консоли:\n%s", strings.Join(exceptions, "\n"))
	}
}
