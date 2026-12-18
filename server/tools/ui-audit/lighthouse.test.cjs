'use strict';

const {test} = require('node:test');
const assert = require('node:assert/strict');
const {suites, inspectReport} = require('./lighthouse.cjs');

const route = 'msg:1';
function report() {
  return {
    finalDisplayedUrl: 'http://127.0.0.1:18766/#screen=msg%3A1',
    configSettings: {formFactor: 'desktop'},
    categories: {performance: {score: 0.97}},
    audits: {
      'network-requests': {details: {items: [{url: 'http://127.0.0.1:18766/ui?screen=msg%3A1', statusCode: 200}]}},
      'largest-contentful-paint': {numericValue: 2500},
      'cumulative-layout-shift': {numericValue: 0.1},
      'total-blocking-time': {numericValue: 200},
    },
  };
}

test('13 базовых экранов и 3 отдельных экрана календаря', () => {
  assert.equal(new Set(suites.base).size, 13);
  assert.ok(suites.base.includes(route));
  assert.ok(suites.base.includes('mail-client:reply~1'));
  assert.deepEqual(suites.calendar, ['calendar:week~2026-12-17', 'calendar:event~audit', 'calendar:new~2026-12-17']);
});

test('порог включителен, оценка и расстояние до цели указаны отдельно', () => {
  assert.deepEqual(inspectReport(report(), route, 'desktop'), {lcp: 2500, cls: 0.1, tbt: 200, score: 97, gap: 3, failures: []});
});

test('нельзя принять соседнее письмо, отказ или скрытую ошибку Lighthouse', () => {
  const r = report();
  assert.throws(() => inspectReport(r, 'msg:11', 'desktop'), /200/);
  r.audits['network-requests'].details.items[0].statusCode = 403;
  assert.throws(() => inspectReport(r, route, 'desktop'), /200/);
  assert.throws(() => inspectReport({...report(), runtimeError: {message: 'ошибка'}}, route, 'desktop'), /ошибка/);
});

test('нет измерений и оценок — ошибка, все превышения попадают в отчёт', () => {
  const r = report();
  r.categories.performance.score = null;
  r.audits['total-blocking-time'] = {};
  r.audits['largest-contentful-paint'].numericValue++;
  r.audits['cumulative-layout-shift'].numericValue += 0.01;
  const row = inspectReport(r, route, 'desktop');
  assert.equal(row.tbt, null);
  assert.equal(row.gap, null);
  assert.equal(row.score, null);
  assert.deepEqual(row.failures.sort(), ['cls', 'lcp', 'score', 'tbt']);
});

test('запрос к письму не доказывает, что браузер остался на нём и применил нужный профиль', () => {
  const r = report();
  assert.throws(() => inspectReport(r, route, 'mobile'), /профиль/);
  r.finalDisplayedUrl = 'http://127.0.0.1:18766/#screen=inbox';
  assert.throws(() => inspectReport(r, route, 'desktop'), /адрес/);
});
