package api

import (
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// На широком экране разделы центрируются в рейке, а группы раскрываются в соседней панели.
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
	chat := "chat:" + strconv.FormatInt(primaryChatForChromeTest(t, s), 10)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := splashBrowser(t)
	var issues []string
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(1440, 920), chromedp.Navigate(srv.URL+"/#screen="+chat)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, chat)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
 const errors=[];
 const rail=document.querySelector('#menu .desk-rail')?.getBoundingClientRect();
 if (!rail?.width || Math.abs(rail.width - 52) > 1) return ['Неверная ширина рейки'];
 const center=rail.left+rail.width/2;
 for(const section of ['calendar','health','ask']) {
   const icon=document.querySelector('#menu .desk-rail [data-desk-root="'+section+'"] svg');
   const r=icon?.getBoundingClientRect();
   if(!r?.width || Math.abs(r.left+r.width/2-center)>1) errors.push(section+' не по центру рейки');
 }
 const context=document.querySelector('#desk-context')?.getBoundingClientRect();
 if(!context?.width || Math.abs(context.left-rail.right)>1) errors.push('Панель чатов не у края рейки');
 const groups=document.querySelectorAll('#desk-context .desk-context-group > summary');
 if(!groups.length) errors.push('Нет групп чатов');
 for(const summary of groups){
   const mark=getComputedStyle(summary,'::before');
   if(mark.content==='none'||mark.width!=='6px'||mark.height!=='6px'||getComputedStyle(summary).display!=='flex')
     errors.push('Стрелка зависит от метрик шрифта в '+summary.textContent.trim());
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
