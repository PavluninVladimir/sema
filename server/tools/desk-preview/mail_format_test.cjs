const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const { runInNewContext } = require('node:vm');

const path = require.resolve('../../internal/web/static/content_parity.js');

function node(tag = '') {
  return {
    tag, value: '', dataset: {}, hidden: true, open: false, attributes: {}, children: [], options: [],
    style: { setProperty() {} }, handlers: {}, selectionStart: 0, selectionEnd: 0,
    addEventListener(name, fn) { this.handlers[name] = fn; },
    setAttribute(name, value) { this.attributes[name] = value; },
    append(...children) { this.children.push(...children); },
    replaceChildren(...children) { this.children = children; },
    focus() {},
    dispatchEvent(event) { this.handlers[event.type]?.(event); },
    setRangeText(value, start, end) { this.value = this.value.slice(0, start) + value + this.value.slice(end); },
  };
}

function fixture(text, selected = '', rawFormat = '', fresh = true) {
  const body = node('textarea'), input = node('input'), signature = node('input');
  const controls = [Object.assign(node('button'), {dataset: {mailMask: '1'}})];
  const tools = node('div'), sender = node('select'), preview = node('details'), output = node('div');
  const status = node('p'), brush = node('button'), sizes = node('select');
  sizes.options = [node('option')];
  sizes.options[0].value = '12';
  sizes.dataset.mailStyle = 'size';
  const form = {
    closest: () => ({dataset: {screen: fresh ? 'mail-client:reply~24' : 'mail-client:draft~demo'}}),
    querySelector: selector => ({
      '[data-mail-format-tools][hidden]': tools, '[data-mail-format-preview]': preview,
      'input[type=hidden][name=format]': input, 'input[type=hidden][name=signature]': signature,
      'textarea[name=body]': body, 'select[data-mail-signatures]': sender,
    })[selector],
  };
  tools.querySelector = selector => ({
    '[data-mail-format-status]': status, '[data-mail-tool=brush]': brush, '[data-mail-style=size]': sizes,
  })[selector];
  tools.querySelectorAll = selector => selector === '[data-mail-mask]' ? controls : [sizes];
  preview.querySelector = () => output;
  body.value = text;
  input.value = rawFormat;
  signature.value = selected;
  const script = readFileSync(path, 'utf8').replace('  function attach() {', '  globalThis.editor = attachMailEditor;\n  function attach() {');
  const scope = {
    document: {getElementById: () => null, querySelector: () => null, querySelectorAll: () => [], addEventListener() {}, body: {addEventListener() {}},
      createElement: node, createDocumentFragment: () => node('fragment')},
    Event, localStorage: {}, matchMedia: () => ({addEventListener() {}}),
    ResizeObserver: class { disconnect() {} },
  };
  runInNewContext(script, scope);
  scope.editor(form);
  const replace = (start, end, value) => {
    body.selectionStart = start;
    body.selectionEnd = end;
    body.dispatchEvent({type: 'beforeinput', inputType: 'insertText'});
    body.setRangeText(value, start, end);
    body.dispatchEvent({type: 'input'});
  };
  const changeAccount = raw => {
    sender.selectedOptions = [{dataset: {mailSignature: raw}}];
    sender.dispatchEvent({type: 'change'});
  };
  const click = (name, value) => tools.dispatchEvent({type: 'click', target: {closest: () => ({dataset: {[name]: value}})}});
  return {body, changeAccount, click, input, output, replace, signature, status, tools};
}

test('заменяет только автоподпись, включая первый выбор перед цитатой', () => {
  const old = JSON.stringify({name: 'Дом', text: 'Иван'});
  const next = JSON.stringify({name: 'Работа', text: 'Пётр\r\nКоманда'});
  const quote = '\n\n> Исходное письмо';
  const first = fixture(quote);
  first.replace(0, 0, 'Добрый день 👋');
  first.changeAccount(old);
  assert.equal(first.body.value, 'Добрый день 👋\n\nИван' + quote);
  assert.equal(first.signature.value, old);
  first.changeAccount(next);
  assert.equal(first.body.value, 'Добрый день 👋\n\nПётр\nКоманда' + quote);
  assert.equal(first.signature.value, next);
  first.changeAccount('');
  assert.equal(first.body.value, 'Добрый день 👋' + quote);
  assert.equal(first.signature.value, '');
});

test('сохраняет правленую подпись и при неоднозначности не вырезает текст', () => {
  const old = JSON.stringify({text: 'Иван'}), next = JSON.stringify({text: 'Пётр'});
  const corrected = fixture('Текст\n\nИван\n> Цитата', old, '', false);
  corrected.replace(7, 11, 'Иван П.');
  corrected.changeAccount(next);
  assert.equal(corrected.body.value, 'Текст\n\nИван П.\n> Цитата');
  assert.equal(corrected.signature.value, '');
  assert.match(corrected.status.textContent, /Проверьте подпись/);
  const duplicate = fixture('Текст\n\nИван\n\nИван', old, '', false);
  duplicate.changeAccount(next);
  assert.equal(duplicate.body.value, 'Текст\n\nИван\n\nИван');
  assert.equal(duplicate.signature.value, '');
});

test('приписанный к подписи текст остаётся целой строкой после смены ящика', () => {
  const old = JSON.stringify({text: 'Иван'}), next = JSON.stringify({text: 'Пётр'});
  const original = 'Текст\n\nИван';
  const extended = original + ' Петров';
  const editing = fixture(original, old, '', false);
  editing.replace(original.length, original.length, ' Петров');
  assert.equal(editing.signature.value, '');
  const reopened = fixture(extended + '\n> Цитата', old, '', false);
  editing.changeAccount(next);
  reopened.changeAccount(next);
  assert.equal(editing.body.value, extended);
  assert.equal(reopened.body.value, extended + '\n> Цитата');
  assert.equal(reopened.signature.value, '');
  assert.match(editing.status.textContent, /Проверьте подпись/);
  assert.match(reopened.status.textContent, /Проверьте подпись/);

  const distinct = fixture(extended + '\n\nИван\n> Цитата', old, '', false);
  distinct.changeAccount(next);
  assert.equal(distinct.body.value, extended + '\n\nПётр\n> Цитата');
  assert.equal(distinct.signature.value, next);
});

test('при замене подписи сохраняет начертание цитаты и меняет снимок одинакового текста', () => {
  const first = JSON.stringify({name: 'Дом', text: 'Имя'});
  const sameText = JSON.stringify({name: 'Работа', text: 'Имя'});
  const next = JSON.stringify({name: 'Команда', text: 'Надёжная команда'});
  const quote = '\n\n> Цитата';
  const base = '\n\nИмя';
  const size = value => Buffer.byteLength(value, 'utf8');
  const editor = fixture(base + quote, first, JSON.stringify({runs: [{start: size(base + '\n\n> '), end: size(base + quote), mask: 2}]}));
  editor.changeAccount(sameText);
  assert.equal(editor.body.value, base + quote);
  assert.equal(editor.signature.value, sameText);
  editor.changeAccount(next);
  const prefix = '\n\nНадёжная команда';
  assert.equal(editor.body.value, prefix + quote);
  assert.deepEqual(JSON.parse(editor.input.value).runs, [{start: size(prefix + '\n\n> '), end: size(prefix + quote), mask: 2}]);
});

test('оформление проходит в байтах UTF-8 и предпросмотр не интерпретирует HTML', () => {
  const html = '<img src=x onerror=alert(0)>';
  const editor = fixture('А😀' + html);
  editor.body.selectionStart = 1;
  editor.body.selectionEnd = 3;
  editor.click('mailMask', '1');
  assert.deepEqual(JSON.parse(editor.input.value).runs, [{start: 2, end: 6, mask: 1}]);
  editor.replace(0, 0, 'Ж');
  assert.deepEqual(JSON.parse(editor.input.value).runs, [{start: 4, end: 8, mask: 1}]);
  const content = editor.output.children[0].children;
  assert.equal(content[1].tag, 'span');
  assert.equal(content[1].textContent, '😀');
  assert.equal(content[2], html);
  editor.body.selectionStart = 0;
  editor.body.selectionEnd = 4;
  editor.click('mailTool', 'clear');
  assert.equal(editor.input.value, '');
});

test('список сохраняет выделенное оформление, таблица записывает метку Desk', () => {
  const editor = fixture('А\nБ', '', '{"runs":[{"start":0,"end":2,"mask":1}],"face":1}');
  editor.body.selectionEnd = 3;
  editor.click('mailTool', 'number');
  assert.equal(editor.body.value, '1. А\n2. Б');
  assert.ok(JSON.parse(editor.input.value).runs.some(run => run.end >= 5 && run.mask === 1));
  editor.body.selectionStart = 0;
  editor.body.selectionEnd = editor.body.value.length;
  editor.click('mailTool', 'table');
  assert.equal(editor.body.value, '1. А\t \n2. Б\t \n');
  assert.equal(JSON.parse(editor.input.value).runs[0].mask, 64);
});
