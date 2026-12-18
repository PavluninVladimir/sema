'use strict';

const {execFile} = require('node:child_process');
const fs = require('node:fs/promises');
const path = require('node:path');
const {promisify} = require('node:util');

const base = 'http://127.0.0.1:18766';
const suites = {
  base: [
    'inbox', 'msg:1', 'mail-client:reply~1', 'mail-client:new', 'calendar', 'tasks', 'files', 'modules',
    'notifications', 'health', 'queue', 'settings', 'settings:models~classifier',
  ],
  calendar: ['calendar:week~2026-12-17', 'calendar:event~audit', 'calendar:new~2026-12-17'],
};
const limits = {
  lcp: ['largest-contentful-paint', 2500],
  cls: ['cumulative-layout-shift', 0.1],
  tbt: ['total-blocking-time', 200],
};

const screenURL = screen => base + '/#screen=' + encodeURIComponent(screen);

function inspectReport(result, screen, profile) {
  if (result.runtimeError) throw new Error(result.runtimeError.message);
  const loaded = result.audits['network-requests']?.details?.items?.some(item => {
    const url = new URL(item.url);
    return url.origin === base && url.pathname === '/ui' && url.searchParams.get('screen') === screen && item.statusCode === 200;
  });
  if (!loaded) throw new Error('В отчёте нет ответа HTTP 200 для экрана');
  if (result.finalDisplayedUrl !== screenURL(screen)) throw new Error('В браузере открыт другой адрес');
  if (result.configSettings?.formFactor !== profile) throw new Error('В отчёте другой профиль');
  const metrics = {failures: []};
  for (const [name, [id, limit]] of Object.entries(limits)) {
    const value = result.audits[id]?.numericValue;
    metrics[name] = Number.isFinite(value) && value >= 0 ? value : null;
    if (metrics[name] === null || value > limit) metrics.failures.push(name);
  }
  const score = result.categories?.performance?.score;
  metrics.score = Number.isFinite(score) && score >= 0 && score <= 1 ? Math.round(score * 100) : null;
  metrics.gap = metrics.score === null ? null : 100 - metrics.score;
  if (metrics.score === null) metrics.failures.push('score');
  return metrics;
}

async function measure(profile, screen, directory) {
  const {chromium} = require('@playwright/test');
  const cli = path.join(path.dirname(require.resolve('lighthouse/package.json')), 'cli/index.js');
  const reportPath = path.join(directory, screen.replaceAll(':', '-'));
  await promisify(execFile)(process.execPath, [
    cli, screenURL(screen),
    '--quiet', '--only-categories=performance', '--max-wait-for-load=20000',
    '--chrome-flags=--headless=new --no-sandbox --disable-dev-shm-usage',
    '--output=json', '--output=html', '--output-path=' + reportPath,
    ...(profile === 'desktop' ? ['--preset=desktop'] : []),
  ], {
    env: {...process.env, CHROME_PATH: chromium.executablePath()},
    timeout: 55_000,
  });
  const result = JSON.parse(await fs.readFile(reportPath + '.report.json', 'utf8'));
  return inspectReport(result, screen, profile);
}

async function main() {
  const out = process.env.SEMA_LIGHTHOUSE_OUTPUT || '/reports/lighthouse';
  const results = [];
  for (const [suite, screens] of Object.entries(suites)) {
    for (const profile of ['desktop', 'mobile']) {
      const directory = suite === 'base' ? path.join(out, profile) : path.join(out, suite, profile);
      await fs.mkdir(directory, {recursive: true});
      for (const screen of screens) {
        const row = {suite, profile, screen};
        try {
          Object.assign(row, await measure(profile, screen, directory));
        } catch (error) {
          row.error = error.message;
        }
        results.push(row);
        if (row.error || row.failures?.length) {
          console.error(row);
          process.exitCode = 1;
        } else {
          console.log(profile, screen, 'LCP, мс', row.lcp, 'CLS', row.cls, 'TBT, мс', row.tbt, 'оценка', row.score, 'до 100', row.gap);
        }
        await fs.writeFile(path.join(out, 'summary.json'), JSON.stringify(results, null, 2));
      }
    }
  }
}

module.exports = {suites, inspectReport};
if (require.main === module) main().catch(error => {
  console.error(error.message);
  process.exitCode = 1;
});
