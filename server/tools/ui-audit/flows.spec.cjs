'use strict';

const {execFile} = require('node:child_process');
const fs = require('node:fs/promises');
const path = require('node:path');
const {promisify} = require('node:util');
const {expect, test} = require('@playwright/test');

const screen = page => page.locator('#screen');
const {pages} = require('./screens.json');
const savebar = page => page.locator('#save-bar [data-save="save"]');
const classifierSettings = page => screen(page).getByRole('row').filter({hasText: 'Классификатор писем'})
  .getByRole('button', {name: 'Настроить классификатор писем', exact: true});

async function open(page, address) {
  await page.goto('/#screen=' + encodeURIComponent(address));
  await expect(screen(page)).toHaveAttribute('data-screen', address);
}

test('из роли выбираются и сохраняются две модели', async ({page}) => {
  await open(page, 'settings:models');
  await classifierSettings(page).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:models~classifier');
  const reserve = page.locator('[data-form="mail-classifier-model"] select[name="value"]');
  const jev = page.locator('[data-form="jev-mail-policy"] select[name="model"]');
  const reserveValue = await reserve.locator('option[value^="Резерв Qwen"]').getAttribute('value');
  await reserve.selectOption(reserveValue);
  await jev.selectOption('jev-1.14.0');
  await expect(page.locator('#save-bar .what')).toContainText('Изменено 2');
  await savebar(page).click();
  await expect(page.locator('#save-bar')).toBeHidden();
  await page.reload();
  await expect(reserve).toHaveValue(reserveValue);
  await expect(jev).toHaveValue('jev-1.14.0');
});

test('без адресата форма письма показывает ошибку и позволяет сохранить черновик', async ({page}) => {
  await open(page, 'inbox');
  await page.getByRole('button', {name: 'Написать', exact: true}).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'mail-client:new');
  const form = page.locator('form[data-mail-compose]');
  await form.locator('[name=subject]').fill('Черновик Playwright');
  await form.locator('textarea').fill('Тестовый текст');
  const files = form.locator('input[type=file]');
  await files.setInputFiles({
    name: 'example.txt', mimeType: 'text/plain', buffer: Buffer.from('тестовое вложение'),
  });
  await form.locator('button[value^=mail_draft_send]').click();
  await expect(form.locator('[role=alert]')).toBeVisible();
  expect(await files.evaluate(el => el.files.length)).toBe(1);
  await form.locator('button[value^=mail_draft_save]').click();
  await expect(screen(page)).toHaveAttribute('data-screen', /^mail-client:draft~/);
  const draft = await screen(page).getAttribute('data-screen');
  await open(page, 'mail-client:drafts');
  await page.getByText('Черновик Playwright', {exact: true}).first().click();
  await expect(screen(page)).toHaveAttribute('data-screen', draft);
  await expect(form.locator('[name=subject]')).toHaveValue('Черновик Playwright');
  await expect(form.locator('textarea')).toHaveValue('Тестовый текст');
  await expect(form.getByText('example.txt', {exact: false}).first()).toBeVisible();
});

test('календарь проверяет обязательное поле, сохраняет и редактирует событие', async ({page}) => {
  const tomorrow = new Date(Date.now() + 86_400_000).toISOString().slice(0, 10);
  await open(page, 'calendar:new~' + tomorrow);
  const editor = screen(page).locator('.calendar-parity.cp-ready');
  const form = editor.locator('form.cp-form');
  const save = form.getByRole('button', {name: 'Сохранить', exact: true});
  await save.click();
  const validation = editor.locator('.cp-status.cp-error[role=status]');
  await expect(validation).toBeVisible();
  await expect(validation).toContainText('заполните название');
  await expect(screen(page)).toHaveAttribute('data-screen', 'calendar:new~' + tomorrow);
  await form.locator('[name=title]').fill('Планёрка Playwright');
  await form.locator('[name=place]').fill('Кабинет');
  await save.click();
  await expect(screen(page)).toHaveAttribute('data-screen', /^calendar:event~/);
  await form.locator('[name=title]').fill('Планёрка команды Playwright');
  await save.click();
  await expect(editor.getByRole('heading', {name: 'Планёрка команды Playwright', exact: true})).toBeVisible();
  await open(page, 'calendar:month~' + tomorrow);
  await expect(editor.locator('.cp-month').getByRole('link', {name: 'Планёрка команды Playwright', exact: true})).toBeVisible();
});

test('обход пишет фактический переход, задержку и действия формы', async ({baseURL}, testInfo) => {
  const report = testInfo.outputPath('карта-кликов.jsonl');
  await fs.mkdir(path.dirname(report), {recursive: true});
  await promisify(execFile)(process.execPath, [
    path.join(__dirname, 'audit.cjs'), '--base', baseURL, '--start', 'settings:models,settings:models~classifier',
    '--out', report, '--max', '2',
  ], {timeout: 38_000});
  await testInfo.attach('карта кликов', {path: report, contentType: 'application/x-ndjson'});
  const data = (await fs.readFile(report, 'utf8')).trim().split('\n').map(line => JSON.parse(line));
  expect(data.find(e => e.type === 'click' && e.from === 'settings:models' &&
    e.label === 'Пространства и профили' && e.status === 'passed')).toMatchObject({
    modal: true, dialogClosed: true, focusRestored: true,
  });
  expect(data.find(e => e.type === 'click' && e.from === 'settings:models' &&
    e.to === 'settings:models~classifier' && e.status === 'passed')).toMatchObject({
    kind: 'link', msToPaint: expect.any(Number), errors: expect.any(Array),
  });
  expect(data.some(e => e.type === 'click' && e.form === 'jev-mail-policy' &&
    e.kind === 'field' && e.status === 'passed')).toBe(true);
  expect(data.at(-1)).toMatchObject({type: 'end', screens: 2});
});

test('на узком экране обе модели доступны из таблицы ролей', async ({page}) => {
  await page.setViewportSize({width: 390, height: 844});
  await open(page, 'settings:models');
  await classifierSettings(page).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:models~classifier');
  await expect(page.locator('[data-form="mail-classifier-model"] select[name="value"]')).toBeVisible();
  await expect(page.locator('[data-form="jev-mail-policy"] select[name="model"]')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});

test('из предупреждения о застрявшей работе можно открыть её причину', async ({page}) => {
  await open(page, 'health');
  const warning = screen(page).locator('#feed .row').filter({hasText: /Ждут \d+ · застряли [1-9]\d*/});
  await expect(warning).toBeVisible();
  await warning.getByRole('button', {name: 'Открыть', exact: true}).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'queue');
  const failure = screen(page).locator('#exp-queue-session_fold');
  await failure.locator(':scope > summary').click();
  await expect(failure.getByText('Тестовая ошибка свёртки', {exact: false})).toBeVisible();
});

test('удаление OpenRouter закрывает ценовое уведомление', async ({page}) => {
  const title = 'Цены · OpenRouter: новых 1';
  await open(page, 'notifications');
  await expect(page.getByText(title, {exact: true})).toBeVisible();

  await open(page, 'settings:models@provider:OpenRouter~key');
  await page.getByRole('button', {name: 'Удалить…', exact: true}).click();
  await page.getByRole('button', {name: 'Удалить провайдера', exact: true}).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:models~providers');
  await expect(page.locator('#feed').getByText('OpenRouter', {exact: true})).toHaveCount(0);

  await open(page, 'notifications');
  await expect(page.getByText(title, {exact: true})).toHaveCount(0);
});

test('решение в колокольчике, серверы у модуля, сертификат в безопасности', async ({page}) => {
  await open(page, 'settings:overview');
  await expect(page.getByText('Ждут решения', {exact: true})).toHaveCount(0);
  await page.locator('.desk-rail').getByRole('link', {name: /^Уведомления(?: · \d+)?$/}).click({timeout: 5000});
  await expect(screen(page)).toHaveAttribute('data-screen', 'notifications');
  await expect(page.getByText('Роль «Арбитр»: модель не отвечает', {exact: true})).toBeVisible();

  await open(page, 'settings:system');
  await expect(page.getByText('Агенты и инструменты', {exact: true})).toBeVisible();
  await expect(page.locator('#feed').getByText('Серверы', {exact: true})).toHaveCount(0);
  await page.locator('#feed').getByText('Агенты', {exact: true}).click();
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:agents');
  await page.getByRole('link', {name: 'Удостоверяющий центр', exact: true}).click({timeout: 5000});
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:agent-ca');
  await expect(page.getByRole('heading', {name: 'Удостоверяющий центр Сёмы'})).toBeVisible();

  const servers = pages.find(entry => entry.title === 'Серверы под присмотром');
  await open(page, servers.screen);
  await page.getByText('Настройки серверов', {exact: true}).click({timeout: 5000});
  await expect(screen(page)).toHaveAttribute('data-screen', 'settings:servers');
  await expect(page.getByRole('navigation', {name: 'Группы настроек'})).toHaveCount(0);
});

test('настройки, файлы, модули и задачи укладываются в бюджет тёплого запроса', async ({page}, testInfo) => {
  await open(page, 'health');
  const measurements = await page.evaluate(async () => {
    const data = {};
    for (const address of ['settings', 'files', 'modules', 'tasks', 'health']) {
      const ms = [];
      for (let i = 0; i < 6; i++) {
        const start = performance.now();
        const response = await fetch('/ui?screen=' + encodeURIComponent(address), {cache: 'no-store'});
        if (!response.ok) throw new Error(address + ' ответил HTTP ' + response.status);
        await response.arrayBuffer();
        if (i > 0) ms.push(Math.round(performance.now() - start));
      }
      data[address] = ms.sort((a, b) => a - b);
    }
    return data;
  });
  await testInfo.attach('длительность запроса, мс', {
    body: JSON.stringify(measurements), contentType: 'application/json',
  });
  for (const [address, ms] of Object.entries(measurements)) {
    if (ms[2] >= 100) testInfo.annotations.push({type: 'warning', description: address + ' ' + ms[2] + ' мс'});
    expect(ms[2], address + ' медиана пяти запросов, мс').toBeLessThanOrEqual(200);
  }
});

test('тип подключения выбирается по названию и сохраняется в приглашении', async ({page}) => {
  await open(page, 'settings:agents@new');
  const create = page.getByRole('button', {name: 'Создать код'});
  const form = page.locator('form').filter({has: create});
  await expect(form.getByRole('radio', {name: 'Устройство', exact: true})).toBeChecked();
  await form.locator('label.segment:has(input[name=role][value="Шлюз"])').click({timeout: 5000});
  await expect(form.locator('input[name=role][value="Шлюз"]')).toBeChecked();
  await form.locator('[name=name]').fill('Шлюз Playwright');
  await create.click();
  await expect(page.locator('[data-hl="r:invite-code"]')).toContainText('тип «Шлюз»');
  await page.reload();
  await expect(page.locator('#sec-invites-waiting')).toContainText('тип «Шлюз»');
  await expect(page.locator('#feed')).not.toContainText('житель');
});

test('предложение включить пуши не сдвигает карточки уведомлений', async ({page}) => {
  await page.setViewportSize({width: 390, height: 844});
  await open(page, 'notifications');
  const notices = page.locator('#sec-notify-do');
  await expect(notices).toBeVisible();
  const shift = await notices.evaluate(el => {
    window.sema.offerApply(false);
    const top = el.getBoundingClientRect().top;
    window.sema.offerApply(true);
    return el.getBoundingClientRect().top - top;
  });
  await expect(page.locator('#feed .row.offer')).toBeVisible();
  expect(shift).toBe(0);
});

test('долгий запрос можно обновить, перепроверить и закрыть с сохранением истории', async ({page}) => {
  await open(page, 'health');
  const section = screen(page).locator('#fold-slow-requests');
  await section.locator(':scope > summary').click();
  const body = section.locator('#body-slow-requests');
  const original = body.locator('.row-wrap').filter({hasText: '4797 мс · Критическая задержка'});
  await expect(original).toBeVisible();

  await Promise.all([
    page.waitForResponse(response => {
      const {pathname, searchParams} = new URL(response.url());
      return pathname === '/ui' && searchParams.get('part') === 'slow-requests' &&
        response.request().method() === 'GET' && response.ok();
    }),
    body.getByRole('button', {name: 'Обновить список', exact: true}).click(),
  ]);
  await expect(original).toBeVisible();
  await original.getByRole('button', {name: 'Перепроверить'}).click();
  await expect(original).toContainText('Контрольный замер');
  await expect(original).toContainText(/Повторно · \d+ мс/);

  const close = original.getByRole('button', {name: 'Закрыть'});
  if (!await close.isVisible()) await original.getByLabel('Ещё действия').click();
  await close.click();
  await expect(original).toBeHidden();
  await body.getByText('Закрытые', {exact: true}).click();
  await expect(original).toBeVisible();
  await expect(original).toContainText('Контрольный замер');
  await expect(original).toContainText(/Повторно · \d+ мс/);
  await expect(original.getByRole('button', {name: 'Перепроверить'})).toHaveCount(0);
  await expect(original.getByRole('button', {name: 'Закрыть'})).toHaveCount(0);
});

test('оценка Jev включается отдельно в настройках развития', async ({page}) => {
  await open(page, 'settings:learning');
  const jev = page.getByRole('switch', {name: 'Оценивать черновики через Jev'});
  await expect(jev).toHaveAttribute('aria-checked', 'false');
  await jev.click();
  await expect(jev).toHaveAttribute('aria-checked', 'true');
  await page.reload();
  await expect(jev).toHaveAttribute('aria-checked', 'true');
  await jev.click();
  await expect(jev).toHaveAttribute('aria-checked', 'false');
});
