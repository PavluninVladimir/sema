package api

import (
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func TestBrowserJevConfiguredFromRoles(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	modelsFixAdd(t, s, engine.ModelConf{Name: "Резерв Qwen", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Model: "qwen"})
	if err := s.eng.SetRoleField(engine.RoleFilter, "model", "тестовая"); err != nil {
		t.Fatal(err)
	}
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "demo-key"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := rowsDesktop(t, srv.URL, modelsScreen)
	waitScreen(t, ctx, modelsScreen)
	const role = `#feed tr[data-hl="r:role-Фильтр писем"]`
	workPoll(t, ctx, "классификатор находится в таблице ролей",
		`document.querySelector('`+role+`')?.textContent.includes('Классификатор писем')`)
	stnClick(t, ctx, role+` button`)
	waitScreen(t, ctx, modelsScreen+"~classifier")

	workPoll(t, ctx, "роль предлагает модель Jev, запасную модель и её скилл", `
		!!document.querySelector('#feed select[name="model"] option[value="jev-1.14.0"]') &&
		!!document.querySelector('#feed select[name="value"] option[value^="Резерв Qwen"]') &&
		document.querySelector('#feed').textContent.includes('Скилл «Классификация спама»')`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const reserve = document.querySelector('#feed select[name="value"]');
		reserve.value = [...reserve.options].find(o => o.value.startsWith('Резерв Qwen')).value;
		reserve.dispatchEvent(new Event('input', {bubbles:true}));
		reserve.dispatchEvent(new Event('change', {bubbles:true}));
	})()`, nil)); err != nil {
		t.Fatal(err)
	}
	workPoll(t, ctx, "видна полоса сохранения запасной модели", `document.getElementById('save-bar')?.hidden === false`)
	stnClick(t, ctx, `#save-bar [data-save="save"]`)
	workPoll(t, ctx, "запасная модель сохранилась", `
		document.getElementById('save-bar')?.hidden &&
		document.querySelector('#feed select[name="value"] option:checked')?.defaultSelected &&
		document.querySelector('#feed select[name="value"]')?.value.startsWith('Резерв Qwen')`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const model = document.querySelector('#feed select[name="model"]');
		model.value = 'jev-1.14.0';
		model.dispatchEvent(new Event('input', {bubbles:true}));
		model.dispatchEvent(new Event('change', {bubbles:true}));
	})()`, nil)); err != nil {
		t.Fatal(err)
	}
	workPoll(t, ctx, "видна полоса сохранения модели Jev", `document.getElementById('save-bar')?.hidden === false`)
	stnClick(t, ctx, `#save-bar [data-save="save"]`)
	workPoll(t, ctx, "модель Jev сохранилась", `
		document.getElementById('save-bar')?.hidden &&
		document.querySelector('#feed select[name="model"] option:checked')?.defaultSelected &&
		document.querySelector('#feed select[name="model"]')?.value === 'jev-1.14.0'`)
	if s.eng.Role(engine.RoleFilter).Model != "Резерв Qwen" || s.eng.JevPolicy().Model != "jev-1.14.0" {
		t.Fatal("модели не дошли до почтового классификатора")
	}
}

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
	workPoll(t, ctx, "в карточке провайдера есть переход к роли, ключ скрыт",
		`!document.querySelector('#feed [data-form="jev-mail-policy"]') &&
		!document.querySelector('#feed').innerHTML.includes('demo-provider-key')`)
	if s.eng.ProviderKey(engine.TypeSafeProvider) != testKey {
		t.Fatal("ключ TypeSafe не сохранён")
	}

	stnClickText(t, ctx, "#feed button", "Настроить классификатор")
	waitScreen(t, ctx, mailClassifierScreen)
	workPoll(t, ctx, "Jev выключен после подключения ключа",
		`document.querySelector('#feed select[name="mode"]')?.value === 'Выключено'`)
	workType(t, ctx, "daily_usd", "0.001")
	workType(t, ctx, "attempt_usd", "0.0001")
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const mode = document.querySelector('#feed select[name="mode"]');
		mode.value = 'Теневой режим';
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
		 document.querySelector('#feed select[name="mode"]')?.value === 'Теневой режим'`)
	if policy := s.eng.JevPolicy(); policy.Mode != engine.JevShadow || policy.DailyMicros != 1000 || policy.AttemptMicros != 100 {
		t.Fatalf("режим и пределы не дошли до сервера: %+v", policy)
	}

	if err := chromedp.Run(ctx, chromedp.Navigate(srv.URL+"/#screen="+dest)); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, ctx, dest)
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

func TestBrowserJevShowsLaunchControlsBeforeAdvancedSettings(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "demo-key"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	start := mailClassifierScreen
	ctx := rowsDesktop(t, srv.URL, start)
	waitScreen(t, ctx, start)
	var screen struct {
		LaunchControls    bool
		AdvancedCollapsed bool
		Groups            []string
		Instructions      bool
		RoleHeading       bool
	}
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const form = document.querySelector('[data-form="jev-mail-policy"]');
		if (!form) return {};
		const visible = (name) => {
			const el = form.elements.namedItem(name);
			return !!el?.getClientRects().length && !el.closest('details:not([open])');
		};
		return {
			LaunchControls: visible('model') && visible('mode') && visible('daily_usd') && visible('attempt_usd'),
			AdvancedCollapsed: !visible('timeout') && !visible('p95'),
			Groups: [...form.querySelectorAll('details.more-fields:not([open]) summary')].map(e => e.textContent.trim()),
			Instructions: form.textContent.includes('Теневой режим') && form.textContent.includes('лимит на попытку'),
			RoleHeading: document.querySelector('h1')?.textContent.includes('Классификатор писем'),
		};
	})()`, &screen)); err != nil {
		t.Fatal(err)
	}
	if !screen.LaunchControls || !screen.AdvancedCollapsed || !screen.Instructions || !screen.RoleHeading ||
		!slices.Equal(screen.Groups, []string{"Ограничения и тарифы", "Пороги для сравнения"}) {
		t.Fatalf("первый шаг Jev должен показывать режим и лимиты в долларах, а расширенные группы должны быть закрыты: %+v", screen)
	}

}

func TestBrowserJevHighlightsInvalidFieldsAndClearsAfterRepair(t *testing.T) {
	if os.Getenv("SEMA_BROWSER") == "" {
		t.Skip("нужен Chrome: SEMA_BROWSER=1")
	}
	s, _ := testServer(t)
	if err := s.eng.SetProviderKey(engine.TypeSafeProvider, "demo-key"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	start := mailClassifierScreen
	ctx := rowsDesktop(t, srv.URL, start)
	waitScreen(t, ctx, start)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const form = document.querySelector('[data-form="jev-mail-policy"]');
		const change = (el) => {
			el.dispatchEvent(new Event('input', {bubbles:true}));
			el.dispatchEvent(new Event('change', {bubbles:true}));
		};
		form.elements.mode.value = form.elements.mode.querySelector('[value="Теневой режим"]') ? 'Теневой режим' : 'Тень';
		change(form.elements.mode);
		const attempt = form.elements.attempt_usd || form.elements.attempt;
		attempt.value = form.elements.attempt_usd ? '0,000005' : '5';
		change(attempt);
		form.elements.agreed.checked = true;
		change(form.elements.agreed);
		return true;
	})()`, nil)); err != nil {
		t.Fatal(err)
	}
	const save = `#save-bar [data-save="save"]`
	stnClick(t, ctx, save)
	workPoll(t, ctx, "форма получила отказ", `!!document.querySelector('[data-form="jev-mail-policy"] .not-saved:not([hidden])')`)
	var highlighted bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		const f = document.querySelector('[data-form="jev-mail-policy"]');
		const daily = f.elements.daily_usd || f.elements.daily;
		const p95 = f.elements.p95;
		const hasError = (el) => {
			const message = document.getElementById(el.getAttribute('aria-errormessage'));
			return el.getAttribute('aria-invalid') === 'true' && message?.getClientRects().length;
		};
		return !!(hasError(daily) && hasError(p95) && p95.closest('details').open &&
			!(f.elements.attempt_usd || f.elements.attempt).hasAttribute('aria-invalid') &&
			getComputedStyle(daily).borderColor !== getComputedStyle(f.elements.confidence).borderColor);
	})()`, &highlighted)); err != nil || !highlighted {
		t.Fatalf("ошибки должны подсветить дневной бюджет и раскрыть p95, без отметки на корректном лимите: %v", err)
	}
	workType(t, ctx, "daily_usd", "0,001")
	workPoll(t, ctx, "исчезла только подсветка исправленного дневного бюджета", `(() => {
		const f = document.querySelector('[data-form="jev-mail-policy"]');
		return !f.elements.daily_usd.hasAttribute('aria-invalid') && f.elements.p95.hasAttribute('aria-invalid');
	})()`)
	workType(t, ctx, "p95", "250")
	stnClick(t, ctx, save)
	workPoll(t, ctx, "после исправления форма сохранилась", `document.getElementById('save-bar')?.hidden &&
		!document.querySelector('[data-form="jev-mail-policy"] [aria-invalid="true"]')`)
	if p := s.eng.JevPolicy(); p.Mode != engine.JevShadow || p.DailyMicros != 1000 || p.AttemptMicros != 5 ||
		p.MaxP95MS != 250 || !p.ThresholdsAgreed {
		t.Errorf("форма сохранила неверные настройки: %+v", p)
	}
}
