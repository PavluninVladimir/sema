const test = require('node:test');
const assert = require('node:assert/strict');
test('контейнер проверяет геометрию, все пары и доверенный эталон до слияния', () => {
  const ci = require('node:fs').readFileSync(require('node:path').join(__dirname,'../../../.github/workflows/ci.yml'),'utf8').split('  e2e-container:')[1].split('  release:')[0];
  for (const token of ['sema-e2e geometry', 'SEMA_RESIZE=1', 'sema-e2e capture', 'sema-e2e lab', 'vars.SEMA_VISUAL_BASE_SHA', '-pairs 172'])
    assert.ok(ci.includes(token),token);
});
