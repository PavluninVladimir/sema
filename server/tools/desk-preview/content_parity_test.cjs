const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const test = require('node:test');
const { runInNewContext } = require('node:vm');

const script = require.resolve('../../internal/web/static/content_parity.js');

function loadMailList() {
  const handlers = new Map();
  const scope = {
    document: {
      body: { addEventListener() {} },
      addEventListener(name, callback) { handlers.set(name, callback); },
      createElement: button,
      querySelector: () => null,
      querySelectorAll: () => [],
    },
    Event,
    localStorage: {},
    matchMedia: () => ({ addEventListener() {} }),
    ResizeObserver: class { disconnect() {} },
  };
  const source = readFileSync(script, 'utf8').replace(
    '  function attach() {', '  globalThis.testBind = bindMailRows;\n  function attach() {',
  );
  runInNewContext(source, scope, { filename: script });
  assert.equal(typeof scope.testBind, 'function');
  return { bind: scope.testBind, handlers };
}

function button() {
  return {
    dataset: {},
    attributes: new Map(),
    classList: { toggle() {} },
    setAttribute(name, value) { this.attributes.set(name, value); },
    addEventListener(name, callback) { this[name] = callback; },
    focus() { this.focused = true; },
  };
}

function letter(id, { thread = '', unread = false, starred = false } = {}) {
  const elements = { '.item': button(), '.letter-day': {}, '.letter-unread': {} };
  const flags = new Set();
  if (unread) flags.add('data-mail-unread');
  if (starred) flags.add('data-mail-starred');
  return {
    id,
    dataset: { mailThread: thread, mailDay: 'Сегодня' },
    classList: { toggle() {} },
    matches: selector => selector === '.letter',
    hasAttribute: name => flags.has(name),
    querySelector: selector => elements[selector] || null,
    append(toggle) { this.toggle = toggle; },
  };
}

function inbox(letters, { folder = 'inbox', query = '' } = {}) {
  const all = button();
  const filters = [all];
  const rows = {
    children: [...letters],
    append(...items) {
      this.children = this.children.filter(row => !items.includes(row)).concat(items);
    },
  };
  const elements = {
    '.letter-rows': rows,
    '.letter-tools-count': { querySelector: () => all, append: control => filters.push(control) },
    '.letter-filter-empty': {},
    '#search': { defaultValue: query },
  };
  return {
    panel: { dataset: { mailFolder: folder }, querySelector: selector => elements[selector] || null },
    visible: () => rows.children.filter(row => !row.hidden).map(row => row.id),
    filter: mode => filters.find(control => control.dataset.mailFilter === mode),
  };
}

test('Фильтры писем опираются на флаги, цепочки разворачиваются по отдельности', () => {
  const { bind } = loadMailList();
  const head = letter('последнее', { thread: 'chain' });
  const other = letter('отдельное');
  const reply = letter('ответ', { thread: 'chain', unread: true, starred: true });
  const box = inbox([head, other, reply]);
  bind(box.panel);

  assert.deepEqual(box.visible(), ['последнее', 'отдельное']);
  assert.equal(head.querySelector('.letter-unread').hidden, false);
  box.filter('starred').click();
  assert.deepEqual(box.visible(), ['последнее']);
  head.toggle.click();
  assert.deepEqual(box.visible(), ['последнее', 'ответ']);
  assert.equal(head.toggle.attributes.get('aria-expanded'), 'true');
  assert.equal(head.toggle.focused, true);
  box.filter('unread').click();
  assert.deepEqual(box.visible(), ['последнее', 'ответ']);
  box.filter('threads').click();
  head.toggle.click();
  assert.deepEqual(box.visible(), ['последнее']);
});

test('Поиск показывает отдельные совпадения и не переносит фильтр в другую папку', () => {
  const { bind } = loadMailList();
  const source = inbox([letter('отмеченное', { starred: true })]);
  bind(source.panel);
  source.filter('starred').click();

  const head = letter('последнее', { thread: 'chain' });
  const reply = letter('ответ', { thread: 'chain', starred: true });
  const results = inbox([head, reply], { query: 'ответ' });
  bind(results.panel);
  assert.deepEqual(results.visible(), ['ответ']);
  assert.equal(head.toggle, undefined);
  assert.equal(results.filter('starred').attributes.get('aria-pressed'), 'true');

  const other = inbox([letter('прочитанное'), letter('со звездой', { starred: true })], { folder: 'archive' });
  bind(other.panel);
  assert.deepEqual(other.visible(), ['прочитанное', 'со звездой']);
  assert.equal(other.filter('all').attributes.get('aria-pressed'), 'true');
});

test('Enter отправляет поиск, Escape очищает поле и отправляет поиск снова', () => {
  const { handlers } = loadMailList();
  const requests = [];
  const input = {
    value: 'Сверка & отчёт',
    matches: selector => selector.includes('.letter-search #search'),
    dispatchEvent(event) { requests.push([event.type, this.value]); },
  };
  for (const key of ['Enter', 'Escape']) {
    const event = { key, target: input, preventDefault() { this.defaultPrevented = true; } };
    handlers.get('keydown')(event);
    assert.equal(event.defaultPrevented, true);
  }
  assert.deepEqual(requests, [['content-find', 'Сверка & отчёт'], ['content-find', '']]);
});
