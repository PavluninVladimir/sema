package api

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestBrowserTypeSafeProviderWorkflow(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	start := entityAddr(modelsScreen, modelsNew, "")
	ctx := rowsDesktop(t, srv.URL, start)
	waitScreen(t, ctx, start)
	workPoll(t, ctx, "TypeSafe есть среди провайдеров",
		`!!document.querySelector('#feed select[name="provider"] option[value="TypeSafe"]')`)
	if err := chromedp.Run(ctx, chromedp.SetValue(`#feed select[name="provider"]`, engine.TypeSafeProvider, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	const testKey = "demo-provider-key"
	workType(t, ctx, "key", testKey)
	stnClick(t, ctx, `#feed form button[type="submit"]`)
	dest := providerAddr(engine.TypeSafeProvider, providerTabKey)
	waitScreen(t, ctx, dest)
	workPoll(t, ctx, "видны настройки Jev, ключ скрыт",
		`document.querySelector('#feed select[name="mode"]')?.value === 'Выключено' &&
		!document.querySelector('#feed').innerHTML.includes('demo-provider-key')`)
	if s.eng.ProviderKey(engine.TypeSafeProvider) != testKey {
		t.Fatal("ключ TypeSafe не сохранён")
	}

	workType(t, ctx, "daily", "1000")
	workType(t, ctx, "attempt", "100")
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const mode = document.querySelector('#feed select[name="mode"]');
		mode.value = 'Тень';
		mode.dispatchEvent(new Event('input', {bubbles:true}));
		mode.dispatchEvent(new Event('change', {bubbles:true}));
		return true;
	})()`, nil)); err != nil {
		t.Fatal(err)
	}
	workPoll(t, ctx, "видна полоса сохранения", `document.getElementById('save-bar')?.hidden === false`)
	stnClick(t, ctx, `#save-bar [data-save="save"]`)
	workPoll(t, ctx, "сервер сохранил теневой режим",
		`document.getElementById('save-bar')?.hidden &&
		 document.querySelector('#feed select[name="mode"] option:checked')?.defaultSelected &&
		 document.querySelector('#feed select[name="mode"]')?.value === 'Тень'`)
	if policy := s.eng.JevPolicy(); policy.Mode != engine.JevShadow || policy.DailyMicros != 1000 || policy.AttemptMicros != 100 {
		t.Fatalf("режим и пределы не дошли до сервера: %+v", policy)
	}

	const remove = `#sec-provider-danger button[data-confirm]`
	stnClick(t, ctx, remove)
	workPoll(t, ctx, "подтверждение называет провайдера", `document.querySelector('dialog#confirm[open]')?.textContent.includes('TypeSafe')`)
	workPoll(t, ctx, "фокус на отмене", `document.activeElement?.matches('dialog#confirm button.cancel')`)
	if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.Enter)); err != nil {
		t.Fatal(err)
	}
	workPoll(t, ctx, "подтверждение закрыто", `!document.querySelector('dialog#confirm[open]')`)
	if s.eng.ProviderKey(engine.TypeSafeProvider) != testKey {
		t.Fatal("отмена удалила ключ")
	}
	stnClick(t, ctx, remove)
	stnClick(t, ctx, `dialog#confirm button.primary.danger`)
	waitScreen(t, ctx, modelsScreen+"~"+modelsTabProviders)
	if s.eng.ProviderKey(engine.TypeSafeProvider) != "" || s.eng.JevPolicy().Mode != engine.JevOff {
		t.Fatal("после удаления TypeSafe остался подключён")
	}
}
