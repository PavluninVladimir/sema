package api

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/PavluninVladimir/sema/server/internal/store"
)

// Первый экран телефона (ux-audit-fixes 8.3): на 390×844 первая задача
// видна без прокрутки, подпись шапки переносится, а не режется, на
// «Серверах» нет второго «Машины · N» под вкладкой.
func TestBrowserPhoneFirstScreen(t *testing.T) {
	uxSkip(t)
	s, st := testServer(t)
	for i := 0; i < 3; i++ {
		if err := st.SaveHost(&store.Host{Name: fmt.Sprintf("srv-%d", i), Addr: fmt.Sprintf("10.0.0.%d", i+1), User: "root"}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, 2*time.Minute)

	if err := chromedp.Run(ctx, chromedp.Navigate(srv.URL+"/#screen=tasks")); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, "tasks")
	var first struct {
		Top, Bottom, Vh float64
		Wrapped         bool
		Ellipsis        string
	}
	uxRun(t, ctx, `(() => { const r = document.querySelector('#feed .section .row');
	  const b = r.getBoundingClientRect(); const bar = document.querySelector('.phone-tabs, nav.tabbar');
	  const lab = document.querySelector('.header .label'); const cs = getComputedStyle(lab);
	  return { Top: b.top, Bottom: b.bottom, Vh: bar ? bar.getBoundingClientRect().top : innerHeight,
	    Wrapped: cs.whiteSpace !== 'nowrap', Ellipsis: cs.textOverflow }; })()`, &first)
	if first.Bottom > first.Vh {
		t.Errorf("первая задача за краем экрана: низ %.0f при видимых %.0f", first.Bottom, first.Vh)
	}
	if !first.Wrapped || first.Ellipsis == "ellipsis" {
		t.Errorf("подпись шапки режется: %+v", first)
	}

	if err := chromedp.Run(ctx, chromedp.Navigate(srv.URL+"/#screen="+serversScreen)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, serversScreen)
	var twice bool
	uxRun(t, ctx, `[...document.querySelectorAll('#feed .section-heading')].some((h) => /^Машины/.test(h.textContent.trim()))`, &twice)
	if twice {
		t.Error("под вкладкой «Машины» второй заголовок «Машины · N»")
	}
}
