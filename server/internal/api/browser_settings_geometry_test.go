package api

import (
	"net/http/httptest"
	"testing"
	"time"
)

// Общие элементы 080–084 и 141 в OpenPencil. Сравниваем с экспортом 1×,
// не полагаясь на длину названия конкретного MCP-сервера.
func TestBrowserSettingsPhoneGeometry(t *testing.T) {
	uxSkip(t)
	s, _ := rulesMCPFix(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx := phoneChrome(t, srv.URL, time.Minute)
	for _, screen := range []string{settingsRoot, settingsChannels, settingsBehavior, settingsSystem, settingsSecurity, "settings:integrations@sing"} {
		karkasOpen(t, ctx, screen)
		uxPoll(t, ctx, "шрифты настроек", `document.fonts.status === 'loaded'`)
		var errors []string
		uxRun(t, ctx, `(() => {
    const errors = [], panel = document.querySelector('#panel.sections')
    if (!panel) return ['Нет панели настроек']
    const tabs = [...panel.querySelectorAll('.panel-row .item')]
    const routes = ['settings','settings:channels','settings:behavior','settings:system','settings:security','settings:memory']
    const actual = tabs.map(item => item.getAttribute('hx-get'))
    if (actual.join() !== routes.map(route => '/ui?screen='+route).join())
        return ['Неверный список групп '+actual.join(', ')]
    const check = (name, value, want) => {
        if (Math.round(value) !== want) errors.push(name+' '+value+' вместо '+want)
    }
    const box = s => document.querySelector(s).getBoundingClientRect()
    const screen = document.querySelector('#screen').dataset.screen
    const main = screen === 'settings', detail = screen === 'settings:integrations@sing'
    check('панель', panel.getBoundingClientRect().height, 156)
    check('поле поиска', box('#panel .search').height, 44)
    const active = tabs.findIndex(el => el.getAttribute('aria-current') === 'page')
    check('группа', active, detail ? 3 : routes.indexOf(screen))
    const starts = [[10,77,152,253,10],[10,76,153,254,10],[10,76,151,254,10],[10,76,151,252,10],[10,76,151,252,10]]
    tabs.forEach((item, i) => {
        const b = item.getBoundingClientRect()
        check(item.textContent.trim()+' x', b.x, i === 5 ? 135 : starts[active]?.[i])
        check('y', b.y, i >= 4 ? 103 : 57)
        check('кнопка', b.height, 44)
        check('шрифт', parseFloat(getComputedStyle(item).fontSize), 13)
        if (i === active) check('ширина выбранной группы', b.width, [63,73,99,82,121][i])
        if (b.right > panel.getBoundingClientRect().right) errors.push(item.textContent.trim()+' выходит за панель')
    })
    check('заголовок x', box('.header h1').x, 16)
    check('заголовок y', box('.header h1').y, detail ? 196 : 162)
    check('низ шапки', box('.header').bottom, main ? 208 : detail ? 224 : 189)
    if (main) check('шрифт раздела', parseFloat(getComputedStyle(document.querySelector('#feed .section-heading')).fontSize), 13)
    if (detail) check('ссылка назад', parseFloat(getComputedStyle(document.querySelector('.header .crumb')).fontSize), 12)
    return errors
 })()`, &errors)
		for _, err := range errors {
			t.Errorf("%s: %s", screen, err)
		}
	}
}
