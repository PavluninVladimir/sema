const address = '127.0.0.1:' + (process.env.SEMA_GEOMETRY ? '18772' : process.env.SEMA_LAB === '1' ? '18771' : '18770');
const config = require('./playwright.config.cjs');
module.exports = {
  ...config, outputDir: 'test-results/' + address.split(':')[1], testMatch: '**/{capture,*geometry}.cjs', timeout: 900000, workers: 1, reporter: 'list',
  use: {...config.use, baseURL:'http://' + address, browserName: process.env.SEMA_LAB === '1' ? 'chromium' : 'firefox',
    trace: 'off', screenshot: 'off', serviceWorkers:'block'},
  webServer: {...config.webServer, url:'http://' + address + '/api/health', env: {...config.webServer.env, SEMA_UI_AUDIT_STAND:address, SEMA_UI_AUDIT_FIXTURE:'capture'}},
};
