package api

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Координаты общей панели из 001-desktop.png в масштабе 1:1.
func TestBrowserDesktopMenuAlignment(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("запуск с SEMA_BROWSER=1")
	}
	s, st := testServer(t)
	id, err := st.CreateChat("Telegram · Технический форум")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.AddChatMsg(id, "peer", "итог"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := splashBrowser(t)
	var issues []string
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1440, 920),
		chromedp.Navigate(srv.URL+"/#screen=tasks"),
		chromedp.WaitVisible(`#menu [hx-get="/ui?screen=health"] .dot`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
 const errors=[];
 function check(selector,x) {
 const el=document.querySelector('#menu '+selector)
 if(!el){errors.push(selector+' отсутствует');return}
 const r=el.getBoundingClientRect(), actual=r.left+r.width/2
 if(actual!==x) errors.push(selector+' x='+actual+', ожидалось '+x)
 }
 check('[hx-get="/ui?screen=calendar"] svg.item-icon.hue-blue',31)
 check('[hx-get="/ui?screen=health"] .dot',255)
 check('#menu-ask > summary .chevron',255)
 for(const arrow of document.querySelectorAll('#menu .menu-node > summary .chevron')){
   const mark=getComputedStyle(arrow,'::before')
   if(mark.content==='none'||mark.width!=='4px'||mark.height!=='4px'||getComputedStyle(arrow).display!=='grid')
     errors.push('Стрелка зависит от метрик шрифта в '+arrow.closest('details').id)
 }
 return errors
 })()`, &issues)); err != nil {
		t.Fatal(err)
	}
	for _, issue := range issues {
		t.Error(issue)
	}
}

func TestBrowserPhoneMenuAlignment(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("запуск с SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := splashBrowser(t)
	for _, width := range []int64{390, 320} {
		if err := chromedp.Run(ctx, chromedp.EmulateViewport(width, 844), chromedp.Navigate(srv.URL+"/#screen=calendar"), chromedp.WaitVisible("#tabbar .tab", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		for _, screen := range []string{"calendar", "inbox"} {
			if screen == "inbox" {
				if err := chromedp.Run(ctx, chromedp.Click(`#tabbar [hx-get="/ui?screen=inbox"]`, chromedp.ByQuery)); err != nil {
					t.Fatal(err)
				}
			}
			waitScreen(t, ctx, screen)
			var issues []string
			if err := chromedp.Run(ctx, chromedp.Evaluate(`(async () => {
    await document.fonts.ready
    const errors=[], bar=document.querySelector('#tabbar'), box=bar.getBoundingClientRect()
    if(box.y!==773||box.height!==71) errors.push('панель y='+box.y+' высота='+box.height)
    const tabs=[...bar.querySelectorAll('.tab')], step=innerWidth/5
    if(tabs.length!==5) errors.push('вкладок '+tabs.length)
    const names=['Меню','Почта','Календарь','Задачи','Чаты']
    const current=document.getElementById('screen').dataset.screen
    tabs.forEach((tab,i)=>{
      const r=tab.getBoundingClientRect(), name=tab.querySelector('.tab-name')
      if(r.x!==i*step||r.width!==step||name.textContent!==names[i]||name.scrollWidth>name.clientWidth||!tab.querySelector('svg.tab-icon'))
        errors.push(name.textContent+' x='+r.x+' ширина='+r.width+' текст='+name.scrollWidth+'/'+name.clientWidth)
      if(tab.classList.contains('selected')!==(name.textContent===(current==='calendar'?'Календарь':'Почта'))) errors.push('выбор '+name.textContent)
    })
    return errors
 })()`, &issues, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })); err != nil {
				t.Fatal(err)
			}
			for _, issue := range issues {
				t.Errorf("%s %d: %s", screen, width, issue)
			}
		}
	}
}
