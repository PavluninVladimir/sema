const assert = require('node:assert/strict');
const fs = require('node:fs');
const { runInNewContext } = require('node:vm');

const app = fs.readFileSync('internal/web/static/app.js', 'utf8');
const shell = fs.readFileSync('internal/web/static/desk_shell.js', 'utf8');
const shellStyle = fs.readFileSync('internal/web/static/desk_shell.css', 'utf8');
const appBlock = (from, to) => app.slice(app.indexOf(from), app.indexOf(to, app.indexOf(from)));
const shellBlock = (from, to) => shell.slice(shell.indexOf(from), shell.indexOf(to, shell.indexOf(from)));
const listeners = new Map();
const classes = { add: () => {}, remove: () => {} };
let popup, focused;
const field = { value: '', handlers: {}, focus() { focused = this; }, addEventListener(name, fn) { this.handlers[name] = fn; } };
const optionsList = { children: [], handlers: {}, addEventListener(name, fn) { this.handlers[name] = fn; },
  appendChild(row) { this.children.push(row); }, set innerHTML(_) { this.children = []; },
  querySelector() { return this.children[0]; },
};
const panel = { contains(node) { return node === centreSelect; }, appendChild(node) { popup = node; } };
const scopedDocument = { closest: () => panel };
const makeSelect = (scope) => ({
  dataset: { optionSet: 'models' }, options: [{ value: 'Сохранённая' }], value: 'Сохранённая',
  getAttribute(name) { return name === 'hx-vals' ? this.action : null; },
  closest() { return scope; }, getBoundingClientRect() { return { left: 10, top: 50, bottom: 80, width: 140 }; },
  focus() { focused = this; }, add(option) { this.options.push(option); },
  dispatchEvent(event) { this.dispatched = event.type; },
});
const centreSelect = makeSelect(scopedDocument);
const mainSelect = makeSelect(null);
const screen = {
  querySelector(sel) {
    if (sel === 'details.fragment[data-fragment="rare"]') return fold;
    assert.equal(sel, '[data-hl="f:agent-listen-listen"]');
    return fold.open && loaded ? highlighted : null;
  },
};
const fold = { open: false, tagName: 'DETAILS', parentElement: screen };
const focusedControl = { focus() { focused = this; } };
let loaded = false;
let scrolled = false;
const highlighted = { parentElement: fold, classList: classes,
  scrollIntoView() { scrolled = true; }, querySelector() { return focusedControl; },
};
const doc = {
  getElementById(id) {
    return { 'option-sets': { textContent: '{"models":["Модель фона"]}' }, 'set-picker': popup, window: {} }[id];
  },
  addEventListener() {},
  createElement(tag) {
    if (tag === 'button') return { setAttribute() {}, addEventListener(name, fn) { this[name] = fn; } };
    return {
      style: {}, handlers: {}, addEventListener(name, fn) { this.handlers[name] = fn; },
      querySelector(sel) { return sel === 'input' ? field : optionsList; }, remove() { popup = null; },
    };
  },
  body: { addEventListener(name, fn) { listeners.set(name, fn); }, appendChild(node) { popup = node; } },
};
const sandbox = {
  sema: {}, document: doc, window: { innerWidth: 1000, innerHeight: 700 },
  CSS: { escape: text => text }, setTimeout() {}, Event,
  Option: function (label, value) { this.label = label; this.value = value; },
};
runInNewContext(appBlock('const optionSets =', '// У длинного варианта') +
  appBlock('let hlPending =', '// «показать» у закрытого поля') +
  'globalThis.openPicker = openPicker;', sandbox);
sandbox.sema.registerSettingsOptions(scopedDocument, { models: ['Сохранённая', 'Искомая · Провайдер', 'Другая'] });
assert.equal(sandbox.openPicker(centreSelect), true);
assert.equal(focused, field);
field.value = 'провайдер';
field.handlers.input();
assert.deepEqual(optionsList.children.map(option => option.textContent), ['Искомая · Провайдер']);
optionsList.children[0].click();
assert.equal(centreSelect.value, 'Искомая · Провайдер');
assert.equal(centreSelect.dispatched, 'change');
assert.equal(mainSelect.value, 'Сохранённая');
assert.equal(focused, centreSelect);
assert.equal(popup, null);
centreSelect.action = '{"action":"set_role_spare","target":"Чаты"}';
sandbox.sema.registerSettingsOptions(scopedDocument, { models: ['Сохранённая', 'нет'] });
sandbox.openPicker(centreSelect);
field.value = 'запасной';
field.handlers.input();
assert.deepEqual(optionsList.children.map(option => option.textContent), ['Без запасной']);
field.handlers.keydown({ key: 'Enter', preventDefault() {} });
assert.equal(centreSelect.value, 'нет', 'display labels must never be submitted as model identifiers');
assert.equal(centreSelect.options.at(-1).label, 'Без запасной');
assert.equal(sandbox.openPicker(mainSelect), true);
assert.deepEqual(optionsList.children.map(option => option.textContent), ['Модель фона']);
sandbox.openPicker(centreSelect);
let stopped = false;
popup.handlers.keydown({ key: 'Escape', preventDefault() {}, stopPropagation() { stopped = true; } });
assert.equal(stopped, true);
assert.equal(focused, centreSelect);
assert.equal(popup, null);
assert.equal(sandbox.sema.revealSetting(screen, 'f:agent-listen-listen', true), false);
assert.equal(fold.open, true);
loaded = true;
assert.equal(sandbox.sema.revealSetting(screen, 'f:agent-listen-listen', true), true);
assert.equal(scrolled, true);
assert.equal(focused, focusedControl);

const changed = { value: '12', defaultValue: '7', dispatchEvent() {} };
const changedField = { dataset: { revision: '40' } };
const revisions = { Event, document: { activeElement: changed }, clearNotice() {},
  touched: (input) => input.value !== input.defaultValue,
};
runInNewContext(appBlock('  const reconcile =', '  const scheduleRead =') +
  'globalThis.reconcile = reconcile;', revisions);
revisions.reconcile(changedField, changed, { revision: '41', value: '7' });
assert.equal(changed.value, '12', 'the edit typed during the save remains in the field');
assert.equal(changed.defaultValue, '7');
assert.equal(changedField.dataset.revision, '41');
revisions.reconcile(changedField, changed, { revision: '39', value: '6' });
assert.equal(changedField.dataset.revision, '41', 'an older response cannot reset the revision');

const location = { origin: 'http://127.0.0.1:8765' };
const focusSelection = (action) => ({
  name: 'value', tagName: 'SELECT', matches: selector => selector === 'select',
  getAttribute: name => name === 'data-centre-hx-vals' ? action : null,
});
const mainModel = focusSelection('{"action":"set_role_model","target":"Чаты"}');
const spareModel = focusSelection('{"action":"set_role_spare","target":"Чаты"}');
const savedFocus = focusSelection('{"action":"set_role_spare","target":"Чаты"}');
const activeTab = { textContent: 'Шлюз' };
const tabs = { getAttribute: () => 'Разделы настройки', querySelector: () => activeTab };
const previousTab = { matches: selector => selector === '[role="tab"]', closest: () => tabs };
const scope = {
  contains: () => false,
  querySelectorAll: selector => selector === '[role="tablist"]' ? [tabs] : [mainModel, spareModel],
};
const routes = [];
const navigation = {
  location, URL, URLSearchParams, Event, sema: { closeSettingsPicker() {} },
  panel: {}, writing: false, searchTimer: null, screenSearchTimer: null, clearTimeout() {}, dirty: () => false,
  openDocument: async (url) => routes.push(url.searchParams.get('screen')),
  body: { replaceChildren() {} }, showCatalog: focus => routes.push(focus ? 'catalog-focus' : 'catalog'),
  catalogRequest: async () => {},
};
runInNewContext(shellBlock('  const settingsAddress', '  function setupCentre') +
  shellBlock('    async function navigate', '    function open(origin)') +
  'Object.assign(globalThis, { settingsFocus, settingsError, navigate, rememberRolePreferences, restoreRolePreferences, confirmRoleChoice, moveSettingsSearch, settingsSearchURL });', navigation);
assert.equal(navigation.settingsFocus(scope, savedFocus, true), spareModel);
assert.equal(navigation.settingsFocus(scope, savedFocus, false), null);
assert.equal(navigation.settingsFocus(scope, previousTab, false), activeTab);
const invite = {
  name: '_кнопка', value: 'invite_agent|agent-a', getAttribute: () => null,
  matches: selector => selector === 'button[type="submit"][name]',
};
const inviteAgain = { ...invite };
assert.equal(navigation.settingsFocus({ contains: () => false,
  querySelectorAll: () => [{ ...invite, value: 'invite_agent|agent-b' }, inviteAgain] }, invite, true), inviteAgain);
assert.equal(navigation.settingsError({ querySelector(selector) {
  assert.equal(selector, '.feed > .column > .error:first-child');
  return { textContent: '  Проверьте имя агента  ' };
} }), 'Проверьте имя агента');

const refused = { dataset: { screen: 'settings:agents@new' },
  querySelector() { return { textContent: 'Имя уже занято' }; } };
const errorStates = [];
const agentDraft = { name: 'агент с черновиком' };
const rejectedWrite = {
  AbortController, address: refused.dataset.screen, screenHeaders() {}, loading: false, writing: false, request: null,
  show: message => errorStates.push(message),
  centreFetch: async () => ({ status: 200, text: async () => 'error fragment' }),
  DOMParser: class { parseFromString() { return { getElementById: () => refused }; } },
  body: { replaceChildren() { delete agentDraft.name; } },
};
runInNewContext(shellBlock('  const settingsAddress', '  function setupCentre') +
  shellBlock('    async function openDocument', '    async function navigate') +
  'globalThis.openDocument = openDocument;', rejectedWrite);

const requests = [];
const form = { elements: [{ name: 'listen', value: 'new', defaultValue: 'old' }] };
const partState = { children: [], containsForm: false, querySelectorAll() { return this.containsForm ? [form] : []; },
  replaceChildren(...children) { this.children = children; },
};
const centerFold = { dataset: { fragment: 'rare' }, querySelector: () => partState };
const centerBody = { contains: node => node === centerFold };
let allowReply;
const sema = {
  syncCount: 0,
  deskSettingsForms: { syncRevisions() { sema.syncCount++; return true; } },
  revealSetting() { return sema.ready; },
};
const partsMock = {
  sema, location, URL, URLSearchParams, AbortController,
  fetch(url, init) {
    requests.push({ url: new URL(url, location.origin), init });
    return new Promise(resolve => { allowReply = () => resolve({ ok: true, text: async () => 'server-part' }); });
  },
  DOMParser: class { parseFromString(markup) { return { body: { childNodes: [markup] } }; } },
  encodeURIComponent,
  body: centerBody,
  panel: { hidden: false },
  address: 'settings:agents',
  writing: false,
  highlight: 'f:agent-listen-listen',
  partRequests: new WeakMap(),
  prepareDocument() {},
  phone: { matches: true },
  show() {},
  updateSaveBar() {},
};
runInNewContext(shellBlock('  const settingsAddress', '  function connectionAddress') +
  shellBlock('    async function centreFetch', '    function updateSaveBar') +
  shellBlock('    async function syncSavedRevisions', '    async function writeDrafts') +
  'globalThis.loadPart = loadPart; globalThis.syncSavedRevisions = syncSavedRevisions;',
  partsMock);

const agentSearch = {
  value: '  тонкая & настройка ',
  getAttribute() { return '/ui?screen=settings%3Aagents'; },
};
const agentSearchBox = { search: agentSearch };
let moved;
const agentFeed = { before(bar) { moved = bar; } };
const agentDocument = {
  createElement: () => ({ append(child) { this.child = child; } }),
  querySelector: selector => selector === '#panel .panel-search' ? agentSearchBox : null,
};
const agentFragment = {
  dataset: { screen: 'settings:agents', contentParity: 'agents' },
  querySelector: selector => selector === '.feed' ? agentFeed : null,
};
navigation.moveSettingsSearch(agentDocument, agentFragment);
assert.equal(moved.className, 'filters-bar');
assert.equal(moved.child, agentSearchBox);
moved = null;
navigation.moveSettingsSearch({ ...agentDocument, querySelector: () => null }, agentFragment);
assert.equal(moved, null, 'the client must not add search absent from the authorised response');
assert.equal(navigation.settingsSearchURL(agentSearch, 'settings:agents').searchParams.get('search'), 'тонкая & настройка');
assert.equal(navigation.settingsSearchURL(agentSearch, 'settings:agents~gateway'), null);
agentSearch.value = '';
assert.equal(navigation.settingsSearchURL(agentSearch, 'settings:agents').searchParams.has('search'), false);
assert.equal(navigation.settingsSearchURL({ ...agentSearch, getAttribute: () => 'https://remote.example.test/ui?screen=settings%3Aagents' }, 'settings:agents'), null);

// GPUI reserves 36% for the request, with the other four columns equal.
const widthRules = [
  /\[data-desk-api\] \.table th:first-child\s*\{\s*width:\s*(\d+)%/,
  /\[data-desk-api\] \.table th:not\(:first-child\)\s*\{\s*width:\s*(\d+)%/,
];
const [requestWidth, metricWidth] = widthRules.map(rule => Number(shellStyle.match(rule)?.[1]));
assert.equal(requestWidth, 36);
assert.equal(requestWidth + metricWidth * 4, 100);

(async () => {
  const previous = { dataset: { rolePreferences: 'embed-model' } };
  const fresh = [{ dataset: { rolePreferences: 'embed-model' } }, { dataset: { rolePreferences: 'image-model' } }];
  const expanded = navigation.rememberRolePreferences({ querySelectorAll: () => [previous] });
  navigation.restoreRolePreferences({ querySelectorAll: () => fresh }, expanded);
  assert.deepEqual(fresh.map(row => row.open), [true, false]);
  let confirmed = false;
  let submitted = 0;
  navigation.sema.confirm = async () => confirmed;
  const chooser = {
    matches: selector => selector === 'select[data-role-confirm]', isConnected: true,
    dataset: { roleConfirm: 'Пересчитать индекс?' },
    options: [{ defaultSelected: true, value: '' }, { value: 'Vector' }],
    value: 'Vector', focus() {},
    dispatchEvent() {
      submitted++;
      navigation.confirmRoleChoice({ target: chooser, stopImmediatePropagation() { assert.fail('confirmed change was trapped twice'); } });
    },
  };
  const change = { target: chooser, stopImmediatePropagation() {} };
  await navigation.confirmRoleChoice(change);
  assert.equal(chooser.value, '');
  assert.equal(submitted, 0);
  chooser.value = 'Vector';
  confirmed = true;
  await navigation.confirmRoleChoice(change);
  assert.equal(submitted, 1);
  await rejectedWrite.openDocument(new URL('/do', location.origin), 'POST');
  assert.deepEqual(errorStates, ['Сохраняю…', 'Имя уже занято']);
  assert.equal(agentDraft.name, 'агент с черновиком', 'HTTP 200 validation error must keep the original form');
  rejectedWrite.dirty = () => true;
  await rejectedWrite.openDocument(new URL('/ui?screen=settings%3Aagents&search=агент', location.origin), 'GET', null, true);
  assert.equal(errorStates.at(-1), 'Сохраните или отмените изменения перед поиском.');
  assert.equal(agentDraft.name, 'агент с черновиком', 'a response must not overwrite edits typed while search was in flight');
  await navigation.navigate('settings:models@provider:на этой машине');
  await navigation.navigate('settings:agents~gateway');
  await navigation.navigate('settings');
  assert.deepEqual(routes, ['settings:models@provider:на этой машине', 'settings:agents~gateway', 'catalog-focus']);
  const part = partsMock.loadPart(centerFold);
  assert.equal(requests[0].url.searchParams.get('screen'), 'settings:agents');
  assert.equal(requests[0].url.searchParams.get('part'), 'rare');
  assert.equal(requests[0].init.headers['X-Sema-Phone'], '1');
  sema.ready = true;
  allowReply();
  await part;
  assert.deepEqual(partState.children, ['server-part']);
  assert.equal(partsMock.highlight, '');
  partState.containsForm = true;
  await partsMock.loadPart(centerFold, { search: 'загрузка' });
  assert.equal(requests.length, 1, 'draft is not overwritten by a lazy-section search');
  form.closest = () => centerFold;
  const sync = partsMock.syncSavedRevisions([form]);
  assert.equal(requests[1].url.searchParams.get('part'), 'rare');
  allowReply();
  assert.equal(await sync, true);
  assert.equal(sema.syncCount, 1);
  console.log('Centre navigation, return focus, model choice, Escape, lazy highlight, draft guard and revision refresh passed');
})().catch(error => { console.error(error); process.exitCode = 1; });

// Opening the workspace from the rail must preserve an unsaved settings form.
const fields = { hidden: false, draft: 'изменение' };
const badge = {
  dataset: { centreOwner: 'Ольга' }, isConnected: true, hasAttribute: s => s === 'data-desk-space',
  setAttribute: (key, value) => { badge[key] = value; }, focus: () => { focused = badge; }
};
const disclosure = { hidden: true, open: false, querySelector() { return { focus() { focused = disclosure; } }; } };
const direct = {
  body: fields, profile: disclosure, panel: { hidden: false, addEventListener() {} }, root: {dataset: {}, removeAttribute() {}},
  background: { querySelectorAll: () => [] }, scrollPosition: 0, scroller: { scrollTop: 164 },
  sema: { closeSettingsPicker() {} }, fit() {}, loading: false, find: () => ({}), launch: null, revealSetting() {},
};
runInNewContext(shellBlock('    function focusCentre()', '    function collect(') +
  'globalThis.open = open; globalThis.hide = hide;', direct);
direct.open(badge);
assert.equal(focused, disclosure);
assert.equal(disclosure.open, true);
assert.equal(disclosure.hidden, false);
assert.equal(direct.scroller.scrollTop, 0);
direct.hide();
assert.equal(direct.scrollPosition, 164);
assert.equal(disclosure.hidden, true);
assert.equal(fields.draft, 'изменение');
assert.equal(focused, badge);
assert.equal(badge['aria-expanded'], 'false');

const editor = { isConnected: true, matches: () => false, getClientRects: () => [{}],
  focus() { focused = editor; } };
const settings = { ...badge, hasAttribute: () => false };
direct.document = { getElementById() { return null; } };
direct.lastFocus = editor;
direct.open(settings);
assert.equal(focused, editor, 'reopening settings restores the draft field');
