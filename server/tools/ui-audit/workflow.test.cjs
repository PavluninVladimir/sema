const test = require('node:test');
const assert = require('node:assert/strict');
test('контейнер проверяет геометрию, все пары и доверенный эталон до слияния', () => {
  const ci = require('node:fs').readFileSync(require('node:path').join(__dirname,'../../../.github/workflows/ci.yml'),'utf8').split('  e2e-container:')[1].split('  release:')[0];
  for (const token of ['sema-e2e geometry', 'SEMA_RESIZE=1', 'sema-e2e capture', 'sema-e2e lab', 'vars.SEMA_VISUAL_BASE_SHA', '-pairs 172'])
    assert.ok(ci.includes(token),token);
});

test('отдельный SHA берётся по номеру PR, push сохраняет основной эталон', () => {
  const ci = require('node:fs').readFileSync(require('node:path').join(__dirname,'../../../.github/workflows/ci.yml'),'utf8');
  assert.ok(ci.includes("github.event_name == 'pull_request' && vars[format('SEMA_VISUAL_BASE_SHA_PR_{0}', github.event.pull_request.number)] || vars.SEMA_VISUAL_BASE_SHA"));
  for (const key of ['BASE_SHA', 'ref'])
    assert.ok(ci.includes(key+': ${{ env.VISUAL_BASE_SHA }}'));
  assert.ok(ci.includes('[[ "$BASE_SHA" =~ ^[0-9a-f]{40}$ ]]'));
});
