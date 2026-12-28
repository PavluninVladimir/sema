'use strict';

const fs = require('node:fs');
const {setTimeout: delay} = require('node:timers/promises');
const {parseArgs} = require('node:util');
const {chromium, firefox} = require('playwright');

const {values: options} = parseArgs({options: {
  base: {type: 'string', default: 'http://127.0.0.1:18766'},
  token: {type: 'string'}, out: {type: 'string', default: 'ui-audit.jsonl'},
  device: {type: 'string', default: 'desktop'}, max: {type: 'string', default: '500'},
  engine: {type: 'string', default: 'firefox'},
  executable: {type: 'string'}, seconds: {type: 'string'},
  start: {type: 'string', default: 'health'}, strict: {type: 'boolean', default: false},
  live: {type: 'boolean', default: false},
}});
const base = new URL(options.base);
const local = ['127.0.0.1', 'localhost', '[::1]'].includes(base.hostname);
if (!local && (!options.live || base.protocol !== 'https:' || !options.token)) {
  throw new Error('Внешний аудит требует --live, HTTPS и путь к токену чтения');
}
const token = options.token ? fs.readFileSync(options.token, 'utf8').trim() : '';
const max = Number(options.max);
const deadline = options.seconds ? Date.now() + Number(options.seconds) * 1000 : Infinity;
if (!Number.isInteger(max) || max <= 0) throw new Error('Неверный предел экранов');
if (options.seconds && !Number.isFinite(deadline)) throw new Error('Неверный предел времени');
const phone = options.device === 'phone';
const engines = {firefox, chromium};
const modalSelector = 'dialog:modal, #desk-settings[aria-modal="true"]:not([hidden])';
if (!Object.hasOwn(engines, options.engine)) throw new Error('Поддерживаются Firefox и Chromium');
const output = fs.openSync(options.out, 'w', 0o600);
const write = (type, fields) => {
  const clean = (_, value) => typeof value === 'string'
    ? value.replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, '[почтовый адрес]')
      .replace(/(bearer |password=|token=|secret=)\S+/gi, '$1[скрыт]')
    : value;
  fs.writeSync(output, JSON.stringify({type, ...fields}, clean) + '\n');
};

function protectedScreen(target) {
  return /^(msg[:@]|threads?[:@]|chat[:@]|ask($|~|:|@)|talk[:@]|file[:@]|draft[:@])/i.test(target);
}

function installObservers() {
  const state = window.__uiAudit = {seq: 0, render: 0, click: 0, entries: {}, changes: []};
  const keyOf = () => document.querySelector('#screen');
  let last;
  new MutationObserver(() => {
    const next = keyOf();
    if (next !== last) {
      last = next;
      state.seq++;
      state.render = performance.now();
    }
  }).observe(document, {subtree: true, childList: true});
  document.addEventListener('pointerdown', () => { state.click = performance.now(); }, true);
  for (const type of ['event', 'layout-shift', 'longtask', 'largest-contentful-paint', 'paint']) {
    if (!PerformanceObserver.supportedEntryTypes.includes(type)) continue;
    state.entries[type] = [];
    const observer = new PerformanceObserver(list => {
      const bucket = state.entries[type];
      bucket.push(...list.getEntries().map(e => ({
        t: e.startTime, duration: e.duration, interaction: e.interactionId || 0,
        input: e.hadRecentInput, value: e.value, name: e.name,
      })));
      if (bucket.length > 3000) bucket.splice(0, bucket.length - 3000);
    });
    observer.observe({type, buffered: true, ...(type === 'event' ? {durationThreshold: 16} : {})});
  }
}

function inspect() {
  const screen = document.querySelector('#screen');
  const label = el => (el.getAttribute('aria-label') || el.labels?.[0]?.textContent ||
    el.getAttribute('title') || el.innerText || el.textContent || el.getAttribute('placeholder') ||
    el.getAttribute('name') || '').replace(/\s+/g, ' ').trim().slice(0, 130);
  const visible = el => !!el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden';
  const errors = [...new Set([...document.querySelectorAll(
    '#screen [role=alert],#screen .alarm,#screen .tone-alert,#screen .not-saved,#screen .field-error,#screen .row,#screen .caption'
  )].filter(el => visible(el) && (el.matches('[role=alert],.alarm,.tone-alert,.not-saved,.field-error') ||
    /ошибка|не удалось|не получен[аоы]?|не ответил|недоступ|не настроен|не подключ|застрял|тайм-аут|отказ|не сохран|не назначен/i.test(label(el))))
    .map(label).filter(Boolean))];

  const seen = new Map();
  const controls = [];
  for (const el of document.querySelectorAll('a[href],button,summary,[data-goto],[hx-get],input:not([type=hidden]),select,textarea,[role=switch]')) {
    if (el.closest('#splash, [hidden], [inert], [aria-hidden=true]') && !el.closest('#menu,#panel')) continue;
    if (el.matches('[data-goto]:not(a,button)') && el.querySelector('a.row-link, button[hx-get]')) continue;
    const pane = el.closest('#tabbar') ? 'tabbar' : el.closest('#menu') ? 'menu' :
      el.closest('#panel') ? 'panel' : 'screen';
    const hx = el.getAttribute('hx-get') || '';
    const href = el.getAttribute('href') || '';
    const parsed = hx.startsWith('/ui?') ? new URL(hx, location.origin) : null;
    let to = el.getAttribute('data-goto') || parsed?.searchParams.get('screen') || '';
    if (!to && href.startsWith('#screen=')) {
      try { to = decodeURIComponent(href.slice(8)); } catch {}
    }
    const form = el.closest('form');
    const submit = el.type === 'submit' && !!form;
    const action = el.getAttribute('data-action') || el.getAttribute('data-act') ||
      (submit ? el.value || form?.querySelector('[name="_кнопка"]')?.value || '' : '');
    const fold = el.tagName === 'SUMMARY';
    const field = el.matches('input,select,textarea');
    if (hx && !el.matches('a,button,input,select,textarea,[role=button],[data-goto]')) continue;
    const navigates = !field && !!(to || hx);
    const external = !!href && !href.startsWith('#') && !to;
    const kind = navigates ? 'link' : external ? 'external' : fold ? 'disclosure' :
      field ? 'field' : (el.getAttribute('hx-post') || submit || el.dataset.confirm || el.dataset.save
        || el.dataset.file || action && !['panel', 'menu-chevron'].includes(action)) ? 'action' : 'control';
    const closed = el.closest('details:not([open])');
    const details = [];
    for (let d = el.parentElement?.closest('details:not([open])'); d; d = d.parentElement?.closest('details:not([open])')) {
      if (el !== d.querySelector(':scope > summary')) {
        const summary = d.querySelector(':scope > summary');
        if (summary) {
          if (!summary.dataset.uiAuditPrepare) summary.dataset.uiAuditPrepare = String(controls.length) + 'd' + details.length;
          details.unshift(summary.dataset.uiAuditPrepare);
        }
      }
    }
    const caption = label(el) || (kind === 'disclosure' ? 'Раскрыть' : el.tagName.toLowerCase());
    const key = [pane, kind, to, hx, action, caption, form?.dataset.form || '', el.getAttribute('name') || ''].join('|');
    const count = (seen.get(key) || 0) + 1;
    seen.set(key, count);
    const id = String(controls.length);
    el.dataset.uiAuditId = id;
    controls.push({id, key: key + '|' + count, label: caption, pane, kind, to, hx, action,
      form: form?.dataset.form || form?.getAttribute('hx-post') || form?.className || '',
      disabled: !!el.disabled || el.getAttribute('aria-disabled') === 'true',
      visible: visible(el), closed: !!closed, details, href: external ? new URL(href, location.origin).origin : '',
      filter: parsed?.searchParams.get('filter') || '', limit: parsed?.searchParams.get('limit') || '',
      fieldType: field ? el.type || el.tagName.toLowerCase() : ''});
  }
  const nav = performance.getEntriesByType('navigation')[0];
  const vitals = window.__uiAudit.entries;
  const last = vitals['largest-contentful-paint']?.at(-1)?.t;
  return {screen: screen?.dataset.screen || '', title: screen?.querySelector('h1')?.innerText || '',
    version: document.querySelector('.menu-footer,.app-version,[data-version]')?.innerText?.trim().slice(0, 90) || '',
    controls, errors, cold: {ttfb: nav?.responseStart ?? null, lcp: last ?? null,
      fcp: vitals.paint?.find(e => e.name === 'first-contentful-paint')?.t ?? null}};
}

async function run() {
  const browser = await engines[options.engine].launch({headless: true, executablePath: options.executable});
  const errors = [];
  const failures = [];
  try {
    const context = await browser.newContext({
      viewport: phone ? {width: 390, height: 844} : {width: 1290, height: 806},
      deviceScaleFactor: phone ? 2 : 1,
      isMobile: phone && options.engine === 'chromium',
      hasTouch: phone && options.engine === 'chromium',
      serviceWorkers: 'block',
    });
    await context.addInitScript(installObservers);
    await context.route('**/*', route => {
      const req = route.request();
      let url;
      try { url = new URL(req.url()); } catch { return route.abort(); }
      if (!['http:', 'https:'].includes(url.protocol)) return route.continue();
      const permitted = url.origin === base.origin &&
        (!options.live || (['GET', 'HEAD'].includes(req.method()) &&
          (url.pathname !== '/ui' || !protectedScreen(url.searchParams.get('screen') || '')) &&
          !/\/(authorize|logout|download)(\/|$)/.test(url.pathname)));
      if (!permitted) return route.abort('blockedbyclient');
      if (!token) return route.continue();
      // Заголовки route.continue наследуются редиректом. Передаём ключ
      // только одному запросу к Сёме и отдаём перенаправление браузеру
      // отдельным ответом, чтобы следующий запрос прошёл ту же проверку.
      return route.fetch({headers: {...req.headers(), authorization: 'Bearer ' + token}, maxRedirects: 0})
        .then(response => route.fulfill({response})).catch(() => route.abort());
    });
    const page = await context.newPage();
    page.on('pageerror', err => errors.push({kind: 'js', text: String(err.message || err).slice(0, 250)}));
    page.on('console', msg => {
      if (msg.type() === 'error' && !/ERR_BLOCKED_BY_CLIENT/.test(msg.text())) {
        errors.push({kind: 'console', text: msg.text().slice(0, 250)});
      }
    });
    page.on('response', res => {
      const url = new URL(res.url());
      if (url.origin === base.origin && res.status() >= 400) {
        errors.push({kind: 'http', status: res.status(), path: url.pathname});
      }
    });

    const screenWait = async (target, seq = 0) => {
      try {
        await page.waitForFunction(({wanted, before}) => {
          const screen = document.querySelector('#screen');
          return !!screen?.dataset.screen && !screen.matches('.enter-forward,.enter-back') &&
            (screen.dataset.screen === wanted || window.__uiAudit.seq > before) &&
            !document.querySelector('#window.htmx-request');
        }, {wanted: target, before: seq}, {timeout: 2600});
        return true;
      } catch {
        return false;
      }
    };
    const screenState = () => page.evaluate(selector => ({
      screen: document.querySelector('#screen')?.dataset.screen,
      modal: !!document.querySelector(selector),
      seq: window.__uiAudit.seq, filter: document.querySelector('#screen')?.dataset.filter || '',
    }), modalSelector);
    const address = target => new URL('/#screen=' + encodeURIComponent(target), base).href;
    const open = async target => {
      const before = await screenState();
      if (before.screen !== target || before.filter) {
        await page.evaluate(s => {
          location.hash = 'screen=' + encodeURIComponent(s);
        }, target);
        if (!await screenWait(target, before.seq)) {
          await page.goto(address(target), {waitUntil: 'domcontentloaded', timeout: 8000});
          await screenWait(target);
        }
      }
    };
    const click = async selector => {
      const box = await page.evaluate(sel => {
        const el = document.querySelector(sel);
        if (!el) return null;
        el.scrollIntoView({block: 'center', inline: 'nearest'});
        const r = el.getBoundingClientRect();
        const x = Math.max(0, Math.min(innerWidth - 1, (r.left + r.right) / 2));
        const y = Math.max(0, Math.min(innerHeight - 1, (r.top + r.bottom) / 2));
        const hit = document.elementFromPoint(x, y);
        return r.width && r.height && (hit === el || el.contains(hit)) ? [x,y] : null;
      }, selector);
      if (!box) return false;
      if (phone && options.engine === 'chromium') await page.touchscreen.tap(...box);
      else await page.mouse.click(...box);
      return true;
    };
    const panel = async name => {
      if (!phone || !['menu', 'panel'].includes(name)) return true;
      if (await page.evaluate(n => document.getElementById(n)?.classList.contains('open-sheet'), name)) return true;
      for (const prefix of ['#tabbar ', '#screen ', '']) {
        if (await click(prefix + 'button[data-panel="' + name + '"]')) {
          await delay(240);
          return true;
        }
      }
      return false;
    };
    await page.goto(address(options.start.split(',')[0]), {waitUntil: 'domcontentloaded', timeout: 12000});
    if (!await screenWait(options.start.split(',')[0])) throw new Error('Не открылась авторизованная оболочка');
    const first = await page.evaluate(inspect);
    const version = await page.evaluate(async () => {
      try { return (await (await fetch('/api/health')).json()).version || ''; }
      catch { return ''; }
    });
    write('run', {device: options.device, live: options.live, origin: base.origin,
      browser: options.engine + ' ' + browser.version(), version,
      firstScreen: first.screen, cold: first.cold,
      time: new Date().toISOString(), limits: {screens: max, perInteractionTimeoutMs: 2600}});
    const queue = options.start.split(',').filter(Boolean);
    const queued = new Set(queue);
    const enqueue = target => {
      if (!target || queued.has(target) || (options.live && protectedScreen(target)) ||
        /^calendar(~[a-z]+)?[:~]\d{4}-\d{2}/.test(target)) return;
      queue.push(target);
      queued.add(target);
    };
    const visited = new Set();
    const common = new Set();
    let clicks = 0;
    let interrupted = '';
    for (let i = 0; i < queue.length && visited.size < max && Date.now() < deadline; i++) {
      const src = queue[i];
      if (options.live && protectedScreen(src)) continue;
      const startErrors = errors.length;
      await open(src);
      const data = await page.evaluate(inspect);
      if (!data.screen || visited.has(data.screen)) continue;
      visited.add(data.screen);
      const here = data.screen;
      write('screen', {from: here, requested: src, title: data.title, version: data.version, errors: data.errors,
        clientErrors: errors.slice(startErrors), controls: data.controls.length});
      const discovered = new Set(data.controls.map(c => c.key));
      for (const original of data.controls) {
        if (Date.now() >= deadline) {
          interrupted = here;
          break;
        }
        const row = {from: here, label: original.label, kind: original.kind, expected: original.to || null,
          pane: original.pane, form: original.form, fieldType: original.fieldType, action: original.action};
        if (!original.filter && !original.limit) enqueue(original.to);
        const global = ['menu','tabbar'].includes(original.pane);
        if (global && common.has(original.key)) {
          write('click', {...row, status: 'shared'});
          continue;
        }
        if (original.disabled || original.kind === 'external' || original.kind === 'action' ||
            original.fieldType === 'file' || (options.live && protectedScreen(original.to))) {
          write('click', {...row, status: original.disabled ? 'disabled' :
            original.kind === 'external' ? 'external' : 'fixture-only'});
          continue;
        }
        // Clicks on typed fields open focus or controls. Submissions and
        // changes to real data are covered by isolated application tests.
        const eventStart = errors.length;
        await open(here);
        let current = (await page.evaluate(inspect)).controls.find(c => c.key === original.key);
        if (!current || !await panel(original.pane)) {
          write('click', {...row, status: 'not-exposed'});
          continue;
        }
        let prerequisites = 0;
        for (const detail of current.details) {
          if (await click('[data-ui-audit-prepare="' + detail + '"]')) {
            prerequisites++;
            await delay(20);
          }
        }
        current = (await page.evaluate(inspect)).controls.find(c => c.key === original.key);
        if (!current?.visible) {
          write('click', {...row, status: 'not-exposed'});
          continue;
        }
        const selector = '[data-ui-audit-id="' + current.id + '"]';
        const before = await screenState();
        const begin = await page.evaluate(() => {
          window.__uiAudit.click = 0;
          return performance.now();
        });
        if (!await click(selector)) {
          write('click', {...row, status: 'obscured', prerequisites});
          continue;
        }
        clicks++;
        if (global) common.add(original.key);
        let ready = true;
        if (current.kind === 'link') {
          const expectsReplace = before.screen !== current.to || !!current.filter || !!current.limit || !current.to;
          if (expectsReplace) {
            ready = await screenWait(before.screen === current.to ? '' : current.to, before.seq);
          }
        }
        const after = await page.evaluate(async ({start, modalSelector}) => {
          await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
          const state = window.__uiAudit;
          const root = document.querySelector('#screen');
          const startAt = state.click || start;
          const events = (state.entries.event || []).filter(e => e.interaction && e.t >= startAt - 12);
          const layouts = (state.entries['layout-shift'] || []).filter(e => e.t >= startAt);
          const ui = performance.getEntriesByType('resource').filter(e =>
            e.startTime >= startAt - 5 && new URL(e.name, location.href).pathname === '/ui').at(-1);
          return {to: root?.dataset.screen || '', msToPaint: Math.round(performance.now() - startAt),
            modal: !!document.querySelector(modalSelector),
            msToDOM: state.render >= startAt ? Math.round(state.render - startAt) : null,
            eventMs: events.length ? Math.max(...events.map(e => e.duration)) : null,
            layoutShift: Number(layouts.filter(e => !e.input).reduce((sum, e) => sum + e.value, 0).toFixed(4)),
            requestMs: ui ? Math.round(ui.duration) : null,
            ttfbMs: ui ? Math.round(ui.responseStart - ui.requestStart) : null,
            serverTiming: ui ? ui.serverTiming.map(e => [e.name, Math.round(e.duration)]) : []};
        }, {start: begin, modalSelector}).catch(() => ({to: '', msToPaint: null}));
        const destination = await page.evaluate(inspect).catch(() => ({errors: [], controls: []}));
        // Each control starts on the source screen. A modal can cover it
        // without changing the route, so test dismissal before the next click.
        if (!before.modal && after.modal) {
          await page.keyboard.press('Escape');
          after.dialogClosed = await page.waitForFunction(
            selector => !document.querySelector(selector), modalSelector, {timeout: 2600},
          ).then(() => true, () => false);
          after.focusRestored = await page.evaluate(sel => document.activeElement === document.querySelector(sel), selector);
          if (!after.dialogClosed) ready = false;
        }
        if (after.to === here && current.kind === 'disclosure') {
          for (const revealed of destination.controls) {
            if (discovered.has(revealed.key)) continue;
            discovered.add(revealed.key);
            data.controls.push(revealed);
          }
        }
        const status = !ready || !after.to ? 'no-transition' :
          current.kind === 'link' && current.to && after.to !== current.to ? 'redirect' : 'passed';
        write('click', {...row, status, prerequisites, ...after, errors: destination.errors, clientErrors: errors.slice(eventStart)});
        if (status === 'no-transition') failures.push(row);
        if (!current.filter && !current.limit) enqueue(after.to);
      }
      if (visited.size % 10 === 0) console.log(options.device, options.live ? 'live' : 'fixture', visited.size, '/', queue.length, 'clicks', clicks);
    }
    write('end', {screens: visited.size, clicks, pending: queue.filter(s => !visited.has(s)),
      interrupted, failures: failures.length});
    if (options.strict && (failures.length || clicks === 0)) process.exitCode = 1;
  } finally {
    await browser.close();
    fs.closeSync(output);
  }
}
run().catch(error => {
  console.error(error.message);
  process.exitCode = 1;
});
