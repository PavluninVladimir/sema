package api

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/chromedp"
)

// Общий компонент «Навигация / Пять разделов» из OpenPencil, 039-mobile.
func TestBrowserPhoneTabBarDesign(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("запуск с SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := splashBrowser(t)
	var issues []string
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(390, 844),
		chromedp.Navigate(srv.URL+"/#screen=calendar"),
		chromedp.WaitVisible("#tabbar .tab.selected", chromedp.ByQuery),
		chromedp.Evaluate(`(()=>{
 const errors=[];
 document.querySelectorAll('#tabbar .tab').forEach((tab,i)=>{
 const name=tab.querySelector('.tab-name'),label=name.getBoundingClientRect();
 const icon=tab.querySelector('svg').getBoundingClientRect();
 if(label.y!==806||label.height!==20||label.x!==78*i||label.width!==78) errors.push(name.innerText+' '+JSON.stringify(label));
 if(icon.y!==781||icon.x!==78*i+28||icon.width!==22||icon.height!==22) errors.push('иконка '+i);
 if(i===2 && (name.textContent!=='Календарь' || getComputedStyle(name).fontWeight!=='700' || !tab.querySelector('svg rect[rx]'))) errors.push('вид календаря');
 if(i===3 && (name.textContent!=='Вики' || new URL(tab.getAttribute('hx-get'),location.href).searchParams.get('screen')!=='tasks:personal~wiki')) errors.push('переход в Вики');
 });
 const bell=document.querySelector('.header .phone-bell');
 if(!bell || bell.getAttribute('hx-get')!=='/ui?screen=notifications' || bell.offsetWidth!==44 || bell.offsetHeight!==44) errors.push('уведомления в шапке');
 return errors;
 })()`, &issues)); err != nil {
		t.Fatal(err)
	}
	for _, issue := range issues {
		t.Error(issue)
	}
}
