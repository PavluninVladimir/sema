import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

const html = readFileSync(new URL('./static/index.html', import.meta.url), 'utf8');
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1];

function boot(route) {
  const events = {}, assets = [], window = {matchMedia: () => ({matches:true})};
  const document = {
    createElement: tag => ({tag, remove(){}}),
    head: {appendChild: el => assets.push(el)},
    addEventListener: (key, fn) => { events[key] = fn; },
    getElementById: () => ({dataset:{screen:route}}),
  };
  runInNewContext(script, {
    document, window, location:{hash:'#screen='+encodeURIComponent(route),search:''},
    URLSearchParams, performance, AbortController, setTimeout, clearTimeout, fetch: async () => ({})
  });
  window.sema = {};
  events.DOMContentLoaded();
  events['htmx:after:swap']();
  return {assets, open: window.semaLoadScreenFeature};
}

test('Прямой вход в календарь не запрашивает почту и Вики до перехода', () => {
  assert.doesNotMatch(html, /<script src="\/content_parity/);
  const {assets,open} = boot('calendar:week~2026-12-17');
  assert.equal(assets.length,1);
  assert.match(assets[0].src,/^\/calendar_parity/);
  open('calendar:month');
  assert.equal(assets.length,1);
  open('inbox');
  open('tasks:personal~wiki');
  assert.equal(assets.length,2);
  assert.match(assets[1].src,/^\/content_parity/);
});

test('Прямой вход в Вики использует один предварительно загруженный файл', () => {
  const {assets} = boot('tasks:personal~wiki');
  assert.equal(assets.length,2);
  assert.equal(assets[0].rel,'preload');
  assert.match(assets[1].src,/^\/content_parity/);
  assert.equal(assets[0].href,assets[1].src);
});

test('Обработчики задач загружаются только для списка и карточки', () => {
  assert.doesNotMatch(html, /<script src="\/(task_quick|personal_signals)/);
  for (const route of ['tasks:personal', 'tasks:personal~working@project', 'tasks:personal~done', 'tasks:personal~hub:list:search']) {
    const {assets,open} = boot(route);
    const scripts = () => assets.filter(a=>a.tag==='script').map(a=>a.src.split('?')[0]);
    assert.deepEqual(scripts(),['/content_parity.js','/task_quick.js']);
    open('tasks:personal~edit:1');
    open('tasks:personal~edit:2');
    assert.deepEqual(scripts(),['/content_parity.js','/task_quick.js','/personal_signals.js']);
  }
});
