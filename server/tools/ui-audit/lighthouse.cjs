'use strict';

const {execFile} = require('node:child_process');
const fs = require('node:fs/promises');
const path = require('node:path');
const {promisify} = require('node:util');
const {chromium} = require('@playwright/test');

const base = 'http://127.0.0.1:18766';
const cli = path.join(path.dirname(require.resolve('lighthouse/package.json')), 'cli/index.js');
const screens = [
  'inbox', 'mail-client:new', 'calendar', 'tasks', 'files', 'modules',
  'notifications', 'health', 'queue', 'settings', 'settings:models~classifier',
];
const limits = {
  'largest-contentful-paint': 2500,
  'cumulative-layout-shift': 0.1,
  'total-blocking-time': 200,
};

async function measure(profile, screen, directory) {
  const reportPath = path.join(directory, screen.replaceAll(':', '-'));
  await promisify(execFile)(process.execPath, [
    cli, base + '/#screen=' + encodeURIComponent(screen),
    '--quiet', '--only-categories=performance', '--max-wait-for-load=20000',
    '--chrome-flags=--headless=new --no-sandbox --disable-dev-shm-usage',
    '--output=json', '--output=html', '--output-path=' + reportPath,
    ...(profile === 'desktop' ? ['--preset=desktop'] : []),
  ], {
    env: {...process.env, CHROME_PATH: chromium.executablePath()},
    timeout: 55_000,
  });
  const result = JSON.parse(await fs.readFile(reportPath + '.report.json', 'utf8'));
  if (result.runtimeError) throw new Error(result.runtimeError.message);
  const loaded = result.audits['network-requests']?.details?.items?.some(item => {
    const url = new URL(item.url);
    return url.origin === base && url.pathname === '/ui' && url.searchParams.get('screen') === screen && item.statusCode === 200;
  });
  if (!loaded) throw new Error('В отчёте нет ответа HTTP 200 для экрана');
  for (const [id, limit] of Object.entries(limits)) {
    const value = result.audits[id]?.numericValue;
    if (!Number.isFinite(value) || value > limit) {
      console.error(profile, screen, id, value ?? 'нет замера', 'порог', limit);
      process.exitCode = 1;
    }
  }
  const metrics = Object.keys(limits).map(id => result.audits[id]?.displayValue ?? '—');
  const score = Math.round(result.categories.performance.score * 100);
  console.log(profile, screen, 'LCP', metrics[0], 'CLS', metrics[1], 'TBT', metrics[2], 'оценка', score);
}

async function main() {
  const out = process.env.SEMA_LIGHTHOUSE_OUTPUT || '/reports/lighthouse';
  for (const profile of ['desktop', 'mobile']) {
    const directory = path.join(out, profile);
    await fs.mkdir(directory, {recursive: true});
    for (const screen of screens) {
      try {
        await measure(profile, screen, directory);
      } catch (error) {
        console.error(profile, screen, error.message);
        process.exitCode = 1;
      }
    }
  }
}

main().catch(error => {
  console.error(error.message);
  process.exitCode = 1;
});
