const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const test = require('node:test');
const { runInNewContext } = require('node:vm');

const script = require.resolve('../../internal/web/static/content_parity.js');

function loadMailList(fetch, ajax) {
  const handlers = new Map();
  const bodyHandlers = new Map();
  function listen(map, name, callback) {
    const earlier = map.get(name);
    map.set(name, (...args) => {
      earlier?.(...args);
      callback(...args);
    });
  }
  let screen = null;
  let backButtons = [];
  let queries = {};
  const scope = {
    document: {
      body: { addEventListener(name, callback) { listen(bodyHandlers, name, callback); } },
      addEventListener(name, callback) { listen(handlers, name, callback); },
      createElement: button,
      getElementById: () => screen,
      querySelector: selector => queries[selector] || null,
      querySelectorAll: selector => selector === '[data-memory-return]' ? backButtons : queries[selector] || [],
    },
    AbortController,
    Event,
    URLSearchParams,
    fetch,
    htmx: { ajax },
    window: { sema: {}, addEventListener() {} },
    setInterval() {},

    localStorage: {},
    matchMedia: () => ({ addEventListener() {} }),
    ResizeObserver: class { disconnect() {} },
  };
  const source = readFileSync(script, 'utf8').replace(
    '  function attach() {', `  globalThis.testBind = bindMailRows;
    globalThis.testMail = { composeShortcut, mailDayLinks, loadMailDay, mailClick, syncMailWorkspace,
      setWorkspace: (state, list) => { mailWorkspace = state; bound = list; } };
  function attach() {`,
  );
  runInNewContext(source, scope, { filename: script });
  assert.equal(typeof scope.testBind, 'function');
  return {
    bind: scope.testBind, mail: scope.testMail, handlers, bodyHandlers,
    setScreen(value, buttons = []) { screen = value; backButtons = buttons; },
    setQueries(value) { queries = value; },
  };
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

test('Написать открывается клавишей C в двух раскладках и только разрешённой видимой кнопкой', () => {
  const { mail, setQueries } = loadMailList();
  let opened = 0;
  const controls = 'button[data-mail-compose-launch]';
  const workspace = '#screen[data-mail-workspace]';
  const modal = '#desk-settings:not([hidden]), #window dialog[open], #window form[data-mail-compose]';
  const visible = { getClientRects: () => [1], click: () => opened++ };
  const ignored = [[], [1]].map((rects, i) => ({ disabled: i === 1, getClientRects: () => rects, click: () => assert.fail('Недоступная кнопка') }));
  const event = (key = 'c', rest = {}) => ({
    key, target: { closest: () => null }, preventDefault() { this.defaultPrevented = true; }, ...rest,
  });
  setQueries({ [workspace]: {}, [controls]: [...ignored, visible] });
  for (const key of ['c', 'с']) {
    const press = event(key);
    mail.composeShortcut(press);
    assert.equal(press.defaultPrevented, true);
  }
  for (const extra of [{ctrlKey: true}, {shiftKey: true}, {repeat: true}, {isComposing: true}, {target: {closest: () => ({})}}]) {
    mail.composeShortcut(event('c', extra));
  }
  setQueries({ [workspace]: {}, [controls]: [visible], [modal]: {} });
  mail.composeShortcut(event());
  setQueries({ [controls]: [visible] });
  mail.composeShortcut(event());
  assert.equal(opened, 2);
});

test('Панель берёт только выбранный день и разрешённые ссылки календаря или задач', () => {
  const { mail } = loadMailList();
  const day = '2026-12-28';
  const action = target => ({ action: '$goto', target });
  const event = (title, target) => ({ title, text: '10:00–11:00', actions: [action(target)] });
  const calendar = {
    components: [{style: 'calendar-agenda', children: [
      {id: day, children: [event('Встреча', 'calendar:event~fixture'), event('Чужой адрес', 'https://example.test/')]},
      {id: '2026-12-29', children: [event('Завтра', 'calendar:event~tomorrow')]},
    ]}],
    toolbarActions: [action('calendar:new~' + day)],
  };
  const links = mail.mailDayLinks(calendar, 'calendar', day);
  assert.equal(links.create.target, 'calendar:new~' + day);
  assert.deepEqual(Array.from(links.rows[0].rows, row => row.title), ['Встреча']);
  const tasks = {components: [{type: 'section', title: 'Сегодня', children: [
    {subtitle: 'Задача', actions: [action('tasks:personal~edit:demo-task-1')]},
    {subtitle: 'Недопустимый адрес', actions: [action('tasks:personal~edit:ABC2@other-project')]},
    {subtitle: 'Сторонняя команда', actions: [{action: 'personal_finish', target: 'tasks:personal~edit:ABC3'}]},
  ]}], toolbarActions: [action('tasks:personal~new')]};
  const taskLinks = mail.mailDayLinks(tasks, 'tasks', day);
  assert.equal(taskLinks.create.target, 'tasks:personal~new');
  assert.deepEqual(Array.from(taskLinks.rows[0].rows, row => row.title), ['Задача']);
});

test('Панель отменяет старую загрузку и не показывает данные из потерявшей актуальность вкладки', async () => {
  const requests = [];
  const { mail } = loadMailList((path, options) => new Promise(resolve => requests.push({path, options, resolve})));
  const items = button();
  items.removeAttribute = name => items.attributes.delete(name);
  const date = {};
  const dates = {querySelector: () => date};
  const screen = {
    isConnected: true,
    querySelector: selector => selector === '[data-mail-day-content]' ? items : dates,
    querySelectorAll: () => [],
  };
  const state = {screen, kind: 'day', tab: 'calendar', day: new Date(2026, 11, 28, 12)};
  mail.setWorkspace(state);
  const first = mail.loadMailDay(state);
  state.tab = 'tasks';
  const second = mail.loadMailDay(state);
  assert.equal(requests[0].path, '/api/pwa/calendar?screen=calendar%3Aagenda~2026-12-28');
  assert.equal(requests[0].options.signal.aborted, true);
  assert.equal(requests[1].path, '/api/ui?screen=tasks%3Apersonal');
  assert.equal(requests[1].options.credentials, 'same-origin');
  assert.equal(requests[1].options.cache, 'no-store');
  requests[1].resolve({ok: false, status: 403});
  await second;
  requests[0].resolve({ok: true, json: () => assert.fail('Старый ответ прочитан')});
  await first;
  assert.equal(items.textContent, 'Нет доступа');
  assert.equal(dates.hidden, true);
  assert.equal(items.attributes.has('aria-busy'), false);
});

test('Закрытие панели дня возвращает фокус к меню действий на телефоне', () => {
  const { mail } = loadMailList();
  const summary = button();
  const close = button();
  close.hasAttribute = name => name === 'data-mail-day-close';
  const trigger = button();
  trigger.dataset.mailSection = 'day';
  trigger.closest = selector => selector === '.row-menu' ? {querySelector: () => summary} : null;
  const panel = {};
  const screen = {
    contains: node => node === close,
    querySelector: () => panel,
    querySelectorAll: () => [trigger],
    removeAttribute() {},
  };
  mail.setWorkspace({screen, kind: 'day'});

  assert.ok(mail.mailClick({target: {closest: selector => selector.includes('[data-mail-day-close]') ? close : null}}));
  assert.equal(panel.hidden, true);
  assert.equal(trigger.attributes.get('aria-expanded'), 'false');
  assert.equal(summary.focused, true);
});

test('Переход к Сёме не передаёт контекст письма, возврат восстанавливает адрес и поиск', () => {
  const visits = [];
  const { mail, setScreen } = loadMailList(() => assert.fail('Отправка данных письма'), (method, url) => visits.push({method, url}));
  const chatLink = button();
  chatLink.setAttribute('data-mail-context-link', '');
  chatLink.hash = '#screen=ask';
  chatLink.hasAttribute = name => chatLink.attributes.has(name);
  const origin = {
    contains: node => node === chatLink,
    dataset: {screen: 'mail-client:received~0~14~проба', filter: 'fresh', limit: '25'},
    querySelector: () => null,
  };
  mail.setWorkspace({screen: origin, kind: 'assist'}, {list: {querySelector: () => ({defaultValue: 'Сверка&fixture'})}});
  const click = node => ({
    target: {closest: selector => selector.includes(node === chatLink ? '[data-mail-context-link]' : '[data-mail-context-return]') ? node : null},
    preventDefault() { this.defaultPrevented = true; },
  });
  mail.mailClick(click(chatLink));
  assert.deepEqual(visits[0], {method: 'GET', url: '/ui?screen=ask'});
  const chat = {dataset: {screen: 'chat:10', contentParity: 'chat'}, querySelector: () => null, prepend(node) { this.back = node; }};
  setScreen(chat);
  mail.syncMailWorkspace();
  assert.equal(chat.back.textContent, '‹ К письму');
  mail.mailClick(click(chat.back));
  const returned = new URL(visits[1].url, 'https://owner.example.test');
  assert.equal(returned.searchParams.get('screen'), origin.dataset.screen);
  assert.equal(returned.searchParams.get('search'), 'Сверка&fixture');
  assert.equal(returned.searchParams.get('filter'), 'fresh');
  assert.equal(returned.searchParams.get('limit'), '25');
});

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

test('Кнопки поиска файлов отправляют текущее и очищенное значение', () => {
  const {handlers} = loadMailList();
  const requests = [];
  const input = {
    value: 'Сверка & отчёт',
    dispatchEvent(event) { requests.push([event.type, this.value]); },
  };
  for (const clear of [false, true]) {
    const control = {
      hasAttribute: attribute => clear && attribute === 'data-content-clear',
      closest(selector) {
        if (selector === '[data-content-find], [data-content-clear]') return this;
        if (selector === '.filters-bar, .letter-search') return {querySelector: () => input};
        return null;
      },
    };
    handlers.get('click')({target: control});
  }
  assert.deepEqual(requests, [['content-find', 'Сверка & отчёт'], ['content-find', '']]);
});

test('Из памяти можно вернуться к прежнему проекту и применённому поиску', () => {
  const requests = [];
  const ui = loadMailList(undefined, (...args) => requests.push(args));
  const arrive = (address, defaults, canReturn = false) => {
    const buttons = canReturn ? [button(), button()] : [];
    for (const control of buttons) {
      control.hidden = true;
      control.closest = selector => selector === '[data-memory-return]' ? control : null;
    }
    ui.setScreen({
      dataset: {screen: address},
      querySelector: selector => selector === '#search' && defaults ?
        {defaultValue: defaults, value: 'ещё не отправлено'} : null,
    }, buttons);
    ui.bodyHandlers.get('htmx:after:swap')();
    return buttons;
  };
  const click = target => ui.handlers.get('click')({target});
  const project = 'tasks:personal~wiki@проект';
  const query = 'Итоги & + доп.';
  arrive(project, query);
  const first = arrive('memory', '', true);
  assert.ok(first.every(control => !control.hidden));
  assert.equal(first[0].textContent, '‹ К проекту');
  const second = arrive('memory:graph', '', true);
  assert.ok(second.every(control => !control.hidden));
  assert.equal(requests.length, 0);
  click(second[0]);
  assert.equal(requests.length, 1);
  const [method, path, options] = requests[0];
  assert.equal(method, 'GET');
  const url = new URL(path, 'https://sema.example.test');
  assert.equal(url.pathname, '/ui');
  assert.equal(url.searchParams.get('screen'), project);
  assert.equal(url.searchParams.get('search'), query);
  assert.equal(options.source, second[0]);
  assert.equal(options.target, '#window');

  arrive('files');
  const direct = arrive('memory', '', true);
  assert.ok(direct.every(control => control.hidden));
  click(direct[1]);
  assert.equal(requests.length, 1);
  arrive(project, query);
  assert.deepEqual(arrive('memory:sessions'), []);
  assert.equal(requests.length, 1);
});

function senderCard(address, { exchange = true } = {}) {
  const screen = { dataset: { screen: address }, querySelector: () => null };
  const name = { textContent: 'Анна Образцова', hidden: false };
  const email = { textContent: 'anna@example.test' };
  const status = { textContent: '', hidden: true };
  const details = { hidden: true, children: [], replaceChildren(...rows) { this.children = rows; } };
  const photo = { hidden: true, removeAttribute(attr) { delete this[attr]; } };
  const initials = { hidden: false };
  const toggle = button();
  const close = button();
  const box = {
    hidden: true,
    querySelector(selector) {
      return {'[data-sender-name]': name, '[data-sender-email]': email,
        '[data-sender-details]': details, '[data-sender-status]': status}[selector];
    },
  };
  const disclosure = {
    isConnected: true,
    dataset: { senderKey: 'fixture-sender' },
    closest: selector => selector === '#screen' ? screen : null,
    contains: node => [toggle, close].includes(node),
    hasAttribute: attr => attr === 'data-sender-exchange' && exchange,
    querySelector(selector) {
      return {'#mail-sender-card': box, '[data-sender-toggle]': toggle,
        '[data-sender-photo]': photo, '[data-sender-initials]': initials}[selector];
    },
  };
  box.parentElement = disclosure;
  for (const control of [toggle, close]) {
    control.closest = selector => selector === '.letter-sender-disclosure' ? disclosure
      : selector === '[data-sender-toggle], [data-sender-close]' ? control : null;
    control.hasAttribute = attr => control === toggle && attr === 'data-sender-toggle';
  }
  return {screen, box, disclosure, toggle, close, name, email, status, details, photo, initials};
}

function senderHarness() {
  const requests = [];
  const ui = loadMailList((url, options) => new Promise(resolve => {
    requests.push({url, options, payload: JSON.parse(options.body), answer(body) {
      resolve({ok: true, json: async () => body});
    }});
  }));
  return {
    ...ui,
    requests,
    click(target, isTrusted = true) { ui.handlers.get('click')({target, isTrusted}); },
    escape(target) {
      const event = { key: 'Escape', target, preventDefault() { this.defaultPrevented = true; } };
      ui.handlers.get('keydown')(event);
      assert.equal(event.defaultPrevented, true);
    },
  };
}

const settled = () => new Promise(resolve => setImmediate(resolve));

test('Открытие обычного отправителя показывает имя и адрес без обращений к справочнику', () => {
  const ui = senderHarness();
  const card = senderCard('mail-client:received~0~21~', {exchange: false});
  ui.setScreen(card.screen);
  ui.click(card.toggle, false);
  assert.equal(card.box.hidden, false);
  assert.equal(card.name.textContent, 'Анна Образцова');
  assert.equal(card.email.textContent, 'anna@example.test');
  assert.equal(card.toggle.attributes.get('aria-expanded'), 'true');
  assert.equal(ui.requests.length, 0);
  ui.click(card.close, false);
  assert.equal(card.box.hidden, true);
  ui.click(card.toggle, false);
  ui.escape(card.toggle);
  assert.equal(card.box.hidden, true);
  assert.equal(card.toggle.attributes.get('aria-expanded'), 'false');
  assert.equal(card.toggle.focused, true);
});

test('Запросы Exchange начинаются по нажатию, а ответ рисуется текстом и локальным JPEG', async () => {
  const ui = senderHarness();
  const address = 'mail-client:letter~fixture';
  const card = senderCard(address);
  ui.setScreen(card.screen);
  ui.bodyHandlers.get('htmx:after:swap')();
  assert.equal(ui.requests.length, 0);
  ui.click(card.toggle, false);
  assert.equal(card.box.hidden, false);
  assert.equal(ui.requests.length, 0);
  ui.click(card.close, false);
  assert.equal(card.box.hidden, true);
  ui.click(card.toggle);
  assert.equal(card.status.textContent, 'Поиск в Exchange…');
  assert.deepEqual(ui.requests.map(request => request.payload), [
    {op: 'sender_contact', screen: address, query: 'fixture-sender'},
    {op: 'sender_photo', screen: address, query: 'fixture-sender'},
  ]);
  for (const {url, options} of ui.requests) {
    assert.equal(url, '/api/pwa/sender');
    assert.equal(options.method, 'POST');
    assert.equal(options.credentials, 'same-origin');
    assert.equal(options.cache, 'no-store');
    assert.equal(options.redirect, 'error');
    assert.equal(options.headers['HX-Request'], 'true');
    assert.equal(options.headers['Content-Type'], 'application/json');
    assert.ok(options.headers['X-Sema-TZ']);
  }
  ui.requests[0].answer({contact: {name: 'Имя из справочника', job: '<img src=x>', company: 'Орбита'}});
  ui.requests[1].answer({photo: 'https://example.test/photo'});
  await settled();
  assert.equal(card.name.textContent, 'Имя из справочника');
  assert.deepEqual(Array.from(card.details.children, row => row.textContent), ['<img src=x>', 'Орбита']);
  assert.equal(card.photo.src, undefined);
  assert.equal(card.photo.hidden, true);

  ui.click(card.close, false);
  ui.click(card.toggle);
  ui.requests[2].answer({});
  ui.requests[3].answer({photo: '/9j/2Q=='});
  await settled();
  assert.equal(card.photo.src, 'data:image/jpeg;base64,/9j/2Q==');
  ui.click(card.close);
  assert.equal(card.photo.src, undefined);
  assert.equal(card.initials.hidden, false);
  assert.equal(card.details.hidden, true);
});

test('Закрытие и переход отменяют запросы и отбрасывают старые ответы для того же отправителя', async () => {
  const ui = senderHarness();
  const first = senderCard('mail-client:received~0~21~');
  ui.setScreen(first.screen);
  ui.click(first.toggle);
  ui.escape(first.close);
  assert.ok(ui.requests.slice(0, 2).every(request => request.options.signal.aborted));
  ui.click(first.toggle);
  ui.requests[0].answer({contact: {name: 'Старый ответ'}});
  ui.requests[1].answer({photo: '/9j/2Q=='});
  await settled();
  assert.equal(first.name.textContent, 'Анна Образцова');
  assert.equal(first.photo.src, undefined);

  const next = senderCard('mail-client:received~0~22~');
  first.disclosure.isConnected = false;
  ui.setScreen(next.screen);
  ui.bodyHandlers.get('htmx:after:swap')();
  assert.ok(ui.requests.slice(2, 4).every(request => request.options.signal.aborted));
  ui.click(next.toggle);
  ui.requests[2].answer({contact: {name: 'Ответ для предыдущего письма'}});
  ui.requests[3].answer({photo: '/9j/2Q=='});
  ui.requests[4].answer({contact: {name: 'Ответ для открытого письма'}});
  ui.requests[5].answer({});
  await settled();
  assert.equal(next.name.textContent, 'Ответ для открытого письма');
  assert.equal(next.photo.src, undefined);
});
