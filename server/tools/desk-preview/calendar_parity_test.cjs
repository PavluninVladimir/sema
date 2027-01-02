const assert = require('node:assert/strict');
const fs = require('node:fs');
const { runInNewContext } = require('node:vm');
const { scheduleRows, scheduleDate, quickEntry, planTargets, workGaps } = require('../../internal/web/static/calendar_parity.js');

const day = '2026-12-27';
const earlier = '2026-12-21';
const row = (id, text, role = 'local', caption = '') => ({
  title: id, text, role, caption,
  actions: [{ action: '$goto', target: 'calendar:event~' + id }],
});
const items = [
  row('Спорное время', '11:30–12:30', 'ews:work'),
  row('Позднее событие', '15:00–15:30'),
  row('День проекта', 'Весь день'),
  row('Позднее событие', '15:00–15:30'),
  row('Подготовка', '10:00–10:45', 'local', 'Переговорная «Север»'),
];
const agenda = { id: earlier, meta: '2026-12-28', children: [{ id: day, children: items }] };
assert.deepEqual(scheduleRows(items, new Set(['ews:work'])).map(item => item.title),
  ['День проекта', 'Подготовка', 'Позднее событие']);
assert.equal(scheduleDate(agenda, earlier, day), day);
assert.equal(scheduleDate(agenda, earlier, '2026-12-29'), earlier);
assert.deepEqual(planTargets(agenda, day, new Set(['ews:work'])),
  ['calendar:event~Позднее событие', 'calendar:event~День проекта', 'calendar:event~Подготовка']);
assert.deepEqual(planTargets(agenda, earlier, new Set()), []);
assert.equal(quickEntry('Обед в субботу в 13', day, day).target, 'calendar:new~2027-01-02T13:00');

class Element {
  constructor(tag) {
    this.tag = tag;
    this.children = [];
    this.style = { setProperty() {} };
    this.dataset = {};
    const classes = () => (this.className || '').split(' ').filter(Boolean);
    this.classList = {
      add: name => { this.className = [...new Set([...classes(), name])].join(' '); },
      remove: name => { this.className = classes().filter(item => item !== name).join(' '); },
      contains: name => classes().includes(name),
      toggle: (name, enabled) => enabled ? this.classList.add(name) : this.classList.remove(name),
    };
    this.attributes = new Map();
    this.handlers = new Map();
  }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  addEventListener(name, callback, options) {
    this.handlers.set(name, callback);
    options?.signal?.addEventListener('abort', () => {
      if (this.handlers.get(name) === callback) this.handlers.delete(name);
    });
  }
  setAttribute(name, value) { this.attributes.set(name, value); }
  getAttribute(name) { return this.attributes.get(name); }
  closest() { return this.parent; }
  querySelectorAll() { return []; }
  querySelector(selector) {
    for (const child of this.children) {
      if (selector.startsWith('.') && child.className?.split(' ').includes(selector.slice(1))) return child;
      const nested = child.querySelector(selector);
      if (nested) return nested;
    }
    return null;
  }
  focus() { this.focused = true; }
}

let source = fs.readFileSync('internal/web/static/calendar_parity.js', 'utf8');
source = source.replace('  function mount() {', '  globalThis.Calendar = Calendar;\n  function mount() {');
const scope = {
  document: {
    currentScript: { src: '/calendar_parity.js?v=fixture' },
    createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    addEventListener() {}, querySelector: () => null,
  },
  location: { hash: '' },
  AbortController, URLSearchParams, clearTimeout,
  navigator: {},
};
runInNewContext(source, scope);
const planner = Object.assign(Object.create(scope.Calendar.prototype), {
  agenda, hidden: new Set(['ews:work']), nav: { id: earlier },
  quickText: 'Обед в субботу в 13',
  today: () => day, grid: { style: 'calendar-hours' },
});
const panel = planner.todayPanel();
assert.equal(panel.getAttribute('aria-labelledby'), 'cp-today-title');
assert.equal(panel.children[0].textContent, 'Сегодня, 27 декабря');
assert.equal(panel.children[1].children.length, 3);
const event = panel.children[1].children[1].children[1];
assert.equal(event.children[0].href, '#screen=calendar%3Aevent~' + encodeURIComponent('Подготовка'));
assert.equal(event.children[1].textContent, 'Переговорная «Север»');
const grid = { meta: '09:00-18:00', columns: ['Вс'], children: [{ id: day, style: 'today' }] };
const findLinks = node => [node.href || '', ...node.children.flatMap(findLinks)].filter(Boolean);
planner.doc = { toolbarActions: [] };
assert.equal(findLinks(planner.hours(grid, agenda)).some(href => href.includes('calendar%3Anew')), false);
planner.doc.toolbarActions.push({ action: '$goto', target: 'calendar:new~' + day });
assert.equal(findLinks(planner.hours(grid, agenda)).some(href => href.includes('calendar%3Anew')), true);
const focused = { ...agenda, children: [{id:earlier, level:'selected',children:[]}, ...agenda.children] };
assert.equal(scheduleDate(focused, earlier, day), earlier);
assert.deepEqual(workGaps(items, grid.meta, '09:50'), [[645,690],[750,900],[930,1080]]);
assert.deepEqual(workGaps(items, grid.meta, '18:30'), []);
assert.deepEqual(workGaps(items, 'недоступно', '11:00'), []);
assert.deepEqual(workGaps([{text:'неизвестно'}], grid.meta, '11:00'), []);
const calendar = Object.assign(Object.create(scope.Calendar.prototype), {
  grid, agenda: {...agenda, children:[{id:day,level:'selected',children:items}]},
  nav:{id:day, meta:'10:20'}, hidden:new Set(), today:()=>day, doc:planner.doc,
});
const free=calendar.todayPanel().querySelector('.cp-gaps');
assert.match(free.children[0].textContent,/без учёта событий на весь день/);
assert.equal(free.children[1].textContent,'10:45–11:30, 12:30–15:00, 15:30–18:00');
const allNodes = el => [el, ...el.children.flatMap(allNodes)];
const timetable = calendar.hours(grid, calendar.agenda);
const scroll = timetable.querySelector('.cp-scroll');
assert.equal(scroll.children[0].children[0].classList.contains('cp-day-head'), true);
assert.equal(scroll.children[1].classList.contains('cp-timed'), true);
const cards = allNodes(timetable).filter(el => el.dataset.size);
assert.ok(cards.some(el => el.dataset.size === 'short' && el.querySelector('.cp-event-name').textContent === 'Позднее событие'));
assert.equal(timetable.querySelector('.cp-now').children[0].textContent, '10:20');
assert.equal(timetable.querySelector('.cp-axis').children[10].textContent, '');
const short = cards.find(el => el.querySelector('.cp-event-name').textContent === 'Позднее событие');
assert.equal(short.style.height, '22px');
assert.equal(short.style.top, '721px');
calendar.hidden.add('ews:work');
assert.equal(calendar.todayPanel().querySelector('.cp-gaps'), null);
calendar.hidden.clear();
calendar.calendarUnavailable=true;
assert.equal(calendar.todayPanel().querySelector('.cp-gaps'),null);
assert.equal(calendar.hours(grid, calendar.agenda).querySelector('.cp-gap'), null);
const dock = new Element('div');
planner.renderDock(dock);
assert.equal(dock.children[0].className, 'cp-today');
planner.selected = { screen: 'calendar:event~demo' };
planner.renderDock(dock);
assert.deepEqual(dock.children.map(node => node.className), ['cp-preview']);
planner.selected = null;
planner.showList = true;
planner.renderDock(dock);
assert.equal(dock.hidden, true);
const quick = planner.quickForm({ target: 'calendar:new~' + day });
assert.equal(quick.children[0].children[1].value, 'Обед в субботу в 13');
assert.equal(quick.children[0].children[0].children[0].getAttribute('href'), '/icon-interface.svg?v=fixture#desk-plus');
assert.equal(quick.children[1].textContent, 'Подробнее');
quick.handlers.get('submit')({ preventDefault() {} });
assert.equal(scope.location.hash, '#screen=calendar%3Anew~2027-01-02T13%3A00');
assert.equal(planner.quickText, '');

const prev = { action: '$goto', label: 'Предыдущий период', target: 'calendar:week~' + earlier };
const today = { action: '$goto', label: 'Сегодня', target: 'calendar:week~' + day };
const next = { action: '$goto', label: 'Следующий период', target: 'calendar:week~2027-01-03' };
planner.sidebar = true;
planner.doc.tabs = [{ id: 'calendar:three', title: 'Три дня' }, { id: 'calendar:week', title: 'Неделя' }, { id: 'calendar:month', title: 'Месяц' }];
planner.screen = 'calendar:week';
const toolbar = planner.toolbar({ title: 'Декабрь 2026', actions: [prev, today, next] });
assert.equal(toolbar.querySelector('.cp-month-title').textContent, 'Декабрь 2026');
assert.equal(toolbar.querySelector('.cp-period-arrow').getAttribute('aria-label'), prev.label);
assert.equal(toolbar.querySelector('.cp-period-arrow').children[0].children[0].getAttribute('href'), '/icon-interface.svg?v=fixture#desk-chevron-left');
assert.deepEqual(toolbar.querySelector('.cp-modes').children.map(el => el.textContent), ['Неделя', 'Месяц', 'Список']);
const monthTab = toolbar.querySelector('.cp-modes').children[1];
const navigation = [];
scope.openScreen = (...args) => navigation.push(args);
let prevented = false;
const click = {button: 0, preventDefault() { prevented = true; }};
monthTab.handlers.get('click')({...click, metaKey: true});
assert.equal(prevented, false);
assert.deepEqual(navigation, []);
monthTab.handlers.get('click')(click);
assert.equal(prevented, true);
assert.deepEqual(navigation, [['calendar:month', 0, monthTab]]);
planner.compact = { matches: true };
planner.showList = false;
planner.doc.tabs.unshift({ id: 'calendar:work', title: 'Рабочая неделя' });
planner.doc.tabs.push({ id: 'calendar:year', title: 'Год' });
const compactToolbar = planner.toolbar({title: 'Январь 2027', actions: [prev, today, next]}, planner.doc.toolbarActions[0]);
assert.deepEqual(compactToolbar.querySelector('.cp-modes').children.map(el => el.textContent), ['Неделя', 'Месяц']);
assert.deepEqual(compactToolbar.querySelector('.cp-menu-items').children.map(el => el.textContent),
  ['Рабочая неделя', 'Год', 'Список', 'Календари и приглашения', 'Расписание дня']);
const columns = ['Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс'];
const monthGrid = planner.dateGrid({
  style: 'calendar-month', columns, children: [{id: day, text: '27', actions: [today]}],
});
assert.equal(monthGrid.style.gridTemplateColumns, 'repeat(7,minmax(0,1fr))');
assert.deepEqual(monthGrid.children.slice(0, 7).map(el => el.textContent), columns);
assert.equal(monthGrid.children[7].children[0].style.minWidth, '0');
const mini = planner.mini({ title: 'Декабрь 2026', actions: [prev, next],
  children: [{ id: day, text: '27', title: '27 декабря', style: 'today', level: 'selected', actions: [today] }] });
const miniCell = mini.querySelector('.cp-mini-cell');
assert.equal(miniCell.getAttribute('aria-current'), 'date');
assert.equal(miniCell.querySelector('.cp-mini-number').textContent, '27');
const side = planner.side(null, null);
const switcher = side.querySelector('.cp-side-switch');
assert.equal(switcher.children[0].getAttribute('aria-label'), 'Календарь');
assert.equal(switcher.children[0].getAttribute('aria-pressed'), 'true');
assert.equal(switcher.children[1].children[0].children[0].getAttribute('href'), '/icon-interface.svg?v=fixture#desk-inbox');

const rail = new Element('button');
rail.hidden = true;
scope.document.querySelector = selector => selector === '[data-calendar-rail-toggle]' ? rail : null;
planner.node = new Element('div');
planner.node.append(toolbar, side);
planner.compact = { matches: false };
assert.equal(planner.bindRailToggle(true), true);
assert.equal(rail.hidden, false);
assert.equal(rail.getAttribute('aria-controls'), 'cp-calendar-sources');
rail.handlers.get('click')();
assert.equal(side.hidden, true);
assert.equal(rail.getAttribute('aria-expanded'), 'false');
assert.equal(toolbar.querySelector('.cp-side-toggle').getAttribute('aria-expanded'), 'false');
toolbar.querySelector('.cp-side-toggle').handlers.get('click')();
assert.equal(side.hidden, false);
assert.equal(rail.getAttribute('aria-expanded'), 'true');
planner.bindRailToggle(false);
assert.equal(rail.hidden, true);
assert.equal(rail.handlers.has('click'), false);
scope.document.querySelector = () => null;
assert.equal(planner.bindRailToggle(true), false);
toolbar.querySelector('.cp-side-toggle').handlers.get('click')();
assert.equal(side.hidden, true);

(async () => {
  const calls = [];
  scope.fetch = async (url, init) => {
    calls.push({url, init});
    return {ok: true, json: async () => ({text: 'План [1]', sources: [{
      title: 'Подготовка', detail: '10:00–10:45', target: items[4].actions[0].target,
    }]})};
  };
  planner.screen = 'calendar:seven~' + day;
  planner.planCommand = {label: '✦ План дня', target: day};
  planner.node = new Element('div');
  const toggle = new Element('button');
  toggle.className = 'cp-plan-toggle';
  planner.node.append(toggle, planner.planPanel());
  assert.equal(calls.length, 0, 'mounting the planning panel must never call the model');
  assert.equal(planner.node.querySelector('.cp-plan').hidden, true);
  planner.planOpen = true;
  await planner.runPlan();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, '/api/pwa/calendar?screen=calendar%3Aseven~' + day);
  assert.equal(calls[0].init.credentials, 'same-origin');
  assert.deepEqual(JSON.parse(calls[0].init.body), {
    screen: planner.screen, action: 'calendar_day_plan', target: day,
    params: { events: JSON.stringify(planTargets(agenda, day, planner.hidden)) },
  });
  assert.equal(planner.node.querySelector('.cp-plan-text').textContent, 'План [1]');
  assert.equal(planner.node.querySelector('.cp-plan-source').children[1].getAttribute('aria-label'), 'Открыть «Подготовка»');
  planner.closePlan();
  assert.equal(toggle.focused, true);
  assert.equal(toggle.getAttribute('aria-expanded'), 'false');

  const css = fs.readFileSync('internal/web/static/calendar_parity.css', 'utf8');
  const earlyRules = css.match(/@media \(scripting: enabled\) \{([^@]+?)\n\}/)?.[1];
  assert.match(earlyRules, /\.calendar-parity:not\(\.cp-fallback\)\) > #feed \{ display: none; \}/);
  assert.match(earlyRules, /\.calendar-parity:not\(\.cp-fallback\) \{ flex: 1; min-height: 0; overflow: auto; \}/);
  const desktopRules = css.match(/@media \(width > 800px\) and \(scripting: enabled\) \{([^@]+?)\n\}/)?.[1];
  assert.match(desktopRules, /\.calendar-parity:not\(\.cp-fallback\)\) > \.header \{ display: none; \}/);
  const mobileRules = css.match(/@media \(max-width: 800px\) and \(scripting: enabled\) \{([^@]+?)\n\}/)?.[1];
  assert.match(mobileRules, /\.heading > :not\(\.phone-bell,h1\) \{ display: none; \}/);
  assert.doesNotMatch(mobileRules, /> \.header \{ display: none; \}/);

  const screen = 'calendar:event~demo';
  const loader = Object.assign(Object.create(scope.Calendar.prototype), {
    screen, node: new Element('div'), live: new Element('div'), aborter: new AbortController(),
    detail: () => new Element('article'),
  });
  loader.node.isConnected = true;
  loader.node.parent = new Element('section');
  assert.equal(loader.node.parent.classList.contains('calendar-enhanced'), false);

  const fetchCalls = [];
  scope.fetch = async (url, init) => {
    fetchCalls.push(init.headers['X-Sema-TZ']);
    return {ok: false, text: async () => 'Календарь недоступен'};
  };
  await loader.update();
  assert.equal(loader.node.classList.contains('cp-fallback'), true);
  assert.equal(loader.node.parent.classList.contains('calendar-enhanced'), false);
  assert.equal(loader.live.textContent, 'Календарь недоступен');

  const zone = fetchCalls[0];
  const ok = {ok: true, json: async () => ({screen, heading: 'Встреча'})};
  scope.semaFirstCalendar = {screen, zone, response: Promise.resolve(ok)};
  await loader.update();
  assert.equal(fetchCalls.length, 1, 'ранний ответ заменяет штатный GET');
  assert.equal(scope.semaFirstCalendar, undefined);
  assert.equal(loader.node.classList.contains('cp-fallback'), false);
  assert.equal(loader.node.parent.classList.contains('calendar-enhanced'), true);

  scope.semaFirstCalendar = {screen, zone, response: Promise.resolve({ok: false})};
  await loader.update();
  assert.equal(fetchCalls.length, 2, 'ошибка раннего ответа использует штатный GET');
  assert.equal(loader.node.classList.contains('cp-fallback'), false, 'уже показанный календарь не скрывается после ошибки обновления');

  scope.semaFirstCalendar = {screen: 'calendar:month', zone, response: Promise.resolve(ok)};
  await loader.update();
  assert.equal(fetchCalls.length, 3, 'ответ для другого экрана не используется');
  assert.equal(scope.semaFirstCalendar, undefined);
  console.log('Weekly calendar, explicit local plan request, selected sources and focus passed');
})().catch(error => { console.error(error); process.exitCode = 1; });
