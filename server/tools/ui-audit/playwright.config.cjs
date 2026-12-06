'use strict';

const {defineConfig} = require('@playwright/test');

const baseURL = 'http://127.0.0.1:18766';
module.exports = defineConfig({
  testDir: '.',
  testMatch: '**/*.spec.cjs',
  workers: 1,
  timeout: 45_000,
  reporter: [['list'], ['html', {outputFolder: process.env.SEMA_AUDIT_REPORT_DIR || 'playwright-report', open: 'never'}]],
  outputDir: process.env.SEMA_AUDIT_TEST_OUTPUT || 'test-results',
  use: {baseURL, browserName: 'firefox', trace: 'retain-on-failure', screenshot: 'only-on-failure'},
  webServer: {
    command: process.env.SEMA_AUDIT_SERVER_COMMAND ||
      'go -C ../.. test ./internal/api -run "^TestBrowserUIAuditStand$" -count=1 -timeout 15m -v',
    url: baseURL + '/api/health',
    env: {SEMA_UI_AUDIT_STAND: '127.0.0.1:18766'},
    reuseExistingServer: false,
    timeout: 100_000,
  },
});
