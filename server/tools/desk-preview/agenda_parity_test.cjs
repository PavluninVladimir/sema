const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const { runInNewContext } = require('node:vm');
const {
  midnight, shift, collect, replyData, requestPeer, expirePeer, receivePeer, readRequest, changeAccess,
} = require('../../internal/web/static/agenda_parity.js');

const day = '2026-12-28';
const zone = 'Europe/Samara';
const source = (name, nonce) => ({ name, nonce, origin: `https://${name}.example.org`, window: { closed: false } });
const event = (peer, data) => ({ origin: peer.origin, source: peer.window, data: { channel: 'sema-agenda-v1', nonce: peer.nonce, ...data } });
const task = title => ({ kind: 'task', allDay: true, busy: false, technical: false, title });
const calendar = (title, overrides) => ({ kind: 'event', allDay: false, busy: true, technical: false, title, ...overrides });
const reply = (items, overrides) => ({ visibility: 'details', tasks: true, partial: false, items, ...overrides });
const answer = (request, items) => ({ kind: 'agenda', epoch: request.epoch, seq: request.seq, date: request.date, result: reply(items) });
const workNonce = '11111111-2222-4333-8444-555555555555';
const homeNonce = '99999999-2222-4333-8444-555555555555';

test('Подсказки источников исчезают или меняются независимо от ошибок повестки', async () => {
  class Element {
    constructor() {
      this.children = [];
      this.listeners = new Map();
      this.classList = { add() {}, toggle() {} };
    }
    setAttribute() {}
    closest() { return this; }
    addEventListener(name, callback) { this.listeners.set(name, callback); }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    find(className) {
      if (this.className === className) return this;
      return this.children.map(child => child.find(className)).find(Boolean);
    }
  }
  const marker = new Element();
  const document = new Element();
  document.createElement = () => new Element();
  document.querySelector = () => marker;
  const window = new Element();
  const opened = new Map();
  window.open = url => {
    if (url.hostname === 'lab.example.org') return null;
    const peer = source(url.hostname, new URLSearchParams(url.hash.slice(1)).get('nonce'));
    peer.origin = url.origin;
    peer.window.postMessage = () => {};
    peer.window.close = () => { peer.window.closed = true; };
    opened.set(url.hostname, peer);
    return peer.window;
  };
  const intervals = [];
  const nonce = [workNonce, homeNonce, '22222222-2222-4333-8444-555555555555', '33333333-2222-4333-8444-555555555555'];
  const ownError = 'Не удалось прочитать текущее пространство';
  runInNewContext(fs.readFileSync(require.resolve('../../internal/web/static/agenda_parity.js'), 'utf8'), {
    document, window, URL, URLSearchParams,
    location: { origin: 'https://viewer.example.org', hash: `#screen=agenda&date=${day}`, search: '' },
    sessionStorage: { getItem: () => '[]', setItem() {} },
    crypto: { randomUUID: () => nonce.shift() },
    fetch: async () => ({ ok: false, status: 503, text: async () => ownError }),
    setInterval(callback) { intervals.push(callback); },
    setTimeout() {}, clearTimeout() {}, AbortController,
  });
  document.listeners.get('DOMContentLoaded')();
  await new Promise(resolve => setImmediate(resolve));
  const connect = (name, host) => {
    const form = marker.find('ap-connect');
    form.children[0].value = name;
    form.children[1].value = `https://${host}.example.org`;
    form.listeners.get('submit')({ preventDefault() {} });
  };
  const notices = () => marker.find('ap-connection-status').children.map(child => child.textContent);
  const deliver = (host, data) => window.listeners.get('message')(event(opened.get(host+'.example.org'), data));
  connect('Работа', 'work');
  connect('Дом', 'home');
  connect('Учёба', 'lab');
  assert.deepEqual(notices().map(line => line.split(' · ')[0]), ['Работа', 'Дом', 'Учёба']);
  assert.equal(marker.find('ap-status').textContent, ownError);

  deliver('work', { kind: 'granted', epoch: 1 });
  assert.deepEqual(notices().map(line => line.split(' · ')[0]), ['Дом', 'Учёба']);
  assert.match(notices()[0], /Подтвердите доступ/);
  deliver('work', { kind: 'revoked', epoch: 2 });
  assert.match(notices()[0], /^Работа · Доступ отозван.*Открыть доступ/);

  opened.get('home.example.org').window.closed = true;
  intervals[1]();
  assert.match(notices()[1], /^Дом · Окно закрыто.*Открыть доступ/);
  assert.match(notices()[2], /^Учёба · Браузер заблокировал окно/);
  assert.ok(notices().every(line => !line.includes('Подтвердите доступ')));
  const previous = opened.get('work.example.org');
  connect('Работа', 'work');
  assert.match(notices()[0], /^Работа · Подтвердите доступ/);
  window.listeners.get('message')(event(previous, { kind: 'revoked', epoch: 3 }));
  assert.match(notices()[0], /^Работа · Подтвердите доступ/);
  deliver('work', { kind: 'granted', epoch: 1 });
  assert.deepEqual(notices().map(line => line.split(' · ')[0]), ['Дом', 'Учёба']);
  assert.equal(marker.find('ap-status').textContent, ownError);
});

test('Отзыв и запоздавшие сообщения одного источника не затрагивают другой', () => {
  const work = source('work', workNonce);
  const home = source('home', homeNonce);
  const grant = { kind: 'granted', epoch: 1 };
  assert.equal(receivePeer(event(work, grant), work, day), 'granted');
  assert.equal(receivePeer(event(home, grant), home, day), 'granted');
  const workRequest = requestPeer(work, day, zone, 1000);
  const homeRequest = requestPeer(home, day, zone, 1000);

  assert.equal(receivePeer(event(home, answer(workRequest, [task('Чужая задача')])), work, day, 1001), null);
  assert.equal(receivePeer({ ...event(work, grant), source: home.window }, work, day), null);
  assert.equal(receivePeer(event(work, { ...answer(workRequest, []), nonce: homeNonce }), work, day, 1001), null);
  assert.equal(receivePeer(event(work, answer(workRequest, [task('Работа')])), work, day, 1002), 'agenda');
  assert.equal(receivePeer(event(work, answer(workRequest, [task('Повтор')])), work, day, 1003), null);
  assert.equal(work.result.value.items[0].title, 'Работа');

  assert.equal(receivePeer(event(work, { kind: 'revoked', epoch: 2 }), work, day), 'revoked');
  assert.equal(work.result, null);
  assert.equal(receivePeer(event(work, grant), work, day), null);
  assert.equal(receivePeer(event(work, answer(workRequest, [task('Старое решение')])), work, day, 1004), null);
  assert.equal(requestPeer(work, day, zone, 1004), null);
  assert.equal(receivePeer(event(home, answer(homeRequest, [task('Дом')])), home, day, 1004), 'agenda');
  assert.equal(home.result.value.items[0].title, 'Дом');

  assert.equal(receivePeer(event(work, { kind: 'granted', epoch: 3 }), work, day), 'granted');
  const newRequest = requestPeer(work, day, zone, 1005);
  assert.equal(receivePeer(event(work, { kind: 'revoked', epoch: 2 }), work, day), null);
  assert.equal(receivePeer(event(work, answer(newRequest, [task('Новый доступ')])), work, day, 1006), 'agenda');
});

test('Просроченный запрос, смена дня, повтор и заменённое окно не возвращают старые записи', () => {
  const peer = source('work', workNonce);
  receivePeer(event(peer, { kind: 'granted', epoch: 1 }), peer, day);
  const first = requestPeer(peer, day, zone, 1000);
  assert.equal(receivePeer(event(peer, answer(first, [task('Просрочено')])), peer, day, 11000), null);
  assert.equal(expirePeer(peer, 11000), true);
  const nextDay = shift(day, 1);
  const second = requestPeer(peer, nextDay, zone, 11000);
  assert.equal(receivePeer(event(peer, answer(first, [])), peer, nextDay, 11001), null);
  assert.equal(receivePeer(event(peer, answer(second, [])), peer, day, 11001), null);
  assert.equal(receivePeer(event(peer, { ...answer(second, []), result: null }), peer, nextDay, 11002), 'agenda');
  assert.equal(receivePeer(event(peer, answer(second, [task('Повтор после ошибки')])), peer, nextDay, 11003), null);
  const retry = requestPeer(peer, nextDay, zone, 11004);
  assert.equal(receivePeer(event(peer, answer(retry, [])), peer, nextDay, 11005), 'agenda');
  assert.equal(expirePeer(peer, 41005), true);
  const oldWindow = peer.window;
  peer.window = { closed: false };
  peer.nonce = homeNonce;
  assert.equal(receivePeer({ ...event(peer, { kind: 'granted', epoch: 2 }), source: oldWindow }, peer, day), null);
  requestPeer(peer, day, zone, 42000);
  peer.window.closed = true;
  assert.equal(expirePeer(peer, 42001), true);
  assert.equal(peer.granted, false);
  assert.equal(peer.request, null);
});

test('Источник принимает запрос одного окна и текущего разрешения один раз', () => {
  const peer = source('viewer', workNonce);
  const access = { approved: false, epoch: 0, seq: 0 };
  const read = { kind: 'read', epoch: 1, seq: 1, date: day, tz: zone };
  assert.equal(readRequest(event(peer, read), peer, access), null);
  assert.deepEqual(changeAccess(access, true), { kind: 'granted', epoch: 1 });
  assert.equal(readRequest(event(peer, { ...read, date: '2026-02-31' }), peer, access), null);
  assert.equal(readRequest(event(peer, read), peer, access).seq, 1);
  assert.equal(readRequest(event(peer, read), peer, access), null);
  assert.equal(readRequest(event(peer, { ...read, seq: 2 }), peer, access).seq, 2);
  assert.deepEqual(changeAccess(access, false), { kind: 'revoked', epoch: 2 });
  assert.equal(readRequest(event(peer, { ...read, seq: 3 }), peer, access), null);
  changeAccess(access, true);
  assert.equal(readRequest(event(peer, { ...read, seq: 4 }), peer, access), null);
  assert.equal(readRequest(event(peer, { ...read, epoch: 3, seq: 4 }), peer, access).seq, 4);
});

test('Обзор маскирует закрытые записи и показывает интервалы лишь при полном покрытии', () => {
  const bounds = [midnight(day, zone), midnight(shift(day, 1), zone)];
  const timed = calendar('Секретное название', { start: `${day}T08:00:00+04:00`, end: `${day}T09:00:00+04:00` });
  const sanitized = replyData(reply([task('Личная задача'), { ...timed, notes: 'Личные заметки' },
    calendar('Служебное название', { allDay: true, technical: true }), { ...timed, busy: false }], { visibility: 'busy', tasks: false }));
  assert.deepEqual(sanitized.items.map(item => item.title), ['', '']);
  assert.equal(Object.hasOwn(sanitized.items[0], 'notes'), false);
  const result = collect([['Работа', sanitized], ['Дом', replyData(reply([task('Домашняя задача')]))]], bounds);
  assert.deepEqual(result.items.map(item => item.title), ['Домашняя задача', 'Резерв времени', 'Занято']);
  assert.equal(result.full, 2);
  assert.deepEqual(result.free, []);
  assert.deepEqual(collect([['Дом', replyData(reply([]))], ['Работа', null]], bounds).free, []);
  const hidden = collect([['Работа', replyData(reply([timed], { visibility: 'hidden' }))]], bounds);
  assert.deepEqual(hidden.items, []);
  assert.deepEqual(hidden.missing, ['Работа']);
  assert.equal(replyData(reply([timed], { visibility: 'unknown' })), null);
  const malformed = collect([['Работа', replyData(reply([{ ...timed, start: 'invalid' }]))]], bounds);
  assert.deepEqual(malformed.missing, ['Работа']);
  assert.deepEqual(malformed.free, []);
});
