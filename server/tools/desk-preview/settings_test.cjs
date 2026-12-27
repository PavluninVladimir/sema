const assert = require('node:assert/strict');
const fs = require('node:fs');
const { runInNewContext } = require('node:vm');

const app = fs.readFileSync('internal/web/static/app.js', 'utf8');
const shell = fs.readFileSync('internal/web/static/desk_shell.js', 'utf8');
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
(async () => {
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
  console.log('Centre model search scope, wire value, Escape, lazy highlight, draft guard and revision refresh passed');
})().catch(error => { console.error(error); process.exitCode = 1; });
