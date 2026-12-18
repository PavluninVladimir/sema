const test = require('node:test');
const assert = require('node:assert/strict');
const {catalog} = require('./screens.cjs');
const source = require('./screens.json');
test('у каждой страницы есть два кадра', () => {
  assert.equal(catalog(source).length, 344);
  for (const change of [d=>d.pages.pop(), d=>d.pages[1].id='001', d=>delete d.pages[2].mobile,
      d=>d.pages[0].desktop[0]++, d=>d.pages[0].screen=null]) {
    const d = structuredClone(source);
    change(d);
    assert.throws(()=>catalog(d));
  }
});
test('пустая карточка модуля с правильным адресом не проходит проверку', () => {
  const {checkModule} = require('./screens.cjs');
  for (const [id,title] of [['058','Курсы валют'],['059','NetSchool']]) {
    assert.throws(()=>checkModule(id,'Модуль'));
    checkModule(id,title);
  }
});
test('чтение форума отделяет снимки с непрочитанным сообщением от остальных', () => {
  const {captureGroups} = require('./screens.cjs');
  const pages = catalog(source);
  const {history, unread, beforeForumTasks, forum, normal, tasks} = captureGroups(pages);
  assert.deepEqual([...history,...unread,...beforeForumTasks,...forum,...normal,...tasks].map(x=>x.key).sort(), pages.map(x=>x.key).sort());
  assert.deepEqual(forum.map(x=>x.screen), ['chat:2','chat:2']);
  assert.ok(unread.some(x=>x.key==='039-desktop'));
  assert.ok(normal.some(x=>x.key==='040-desktop'));
  assert.deepEqual(tasks.map(x=>x.id), ['052','053','053','054','054']);
});
test('052 ПК снимается до чтения форума и отдельно от форм', () => {
  const groups = require('./screens.cjs').captureGroups(catalog(source));
  assert.deepEqual(groups.beforeForumTasks.map(x=>x.key), ['052-desktop']);
});
test('журнал и счётчики настроек снимаются до изменений в почте и чатах', () => {
  const {history}=require('./screens.cjs').captureGroups(catalog(source));
  assert.deepEqual(history.map(x=>x.id), ['080','080','084','084','085','085']);
});
