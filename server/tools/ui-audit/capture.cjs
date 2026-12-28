'use strict';
const {test} = require('@playwright/test');
const fs = require('node:fs/promises');
const path = require('node:path');
const {catalog,checkModule,captureGroups} = require('./screens.cjs');
const source = require('./screens.json');

test('Проверка всех экранов на тестовом стенде', async ({browser, baseURL}) => {
  const out = process.env.SEMA_CAPTURE_DIR;
  const lab = browser.browserType().name() === 'chromium';
  if (!out) throw Error('Укажите новый SEMA_CAPTURE_DIR');
  await fs.mkdir(out);
  const rows = [];
  const queue = catalog(source);
  const isCalendar = item => /^calendar(?:$|:)/.test(item.screen);
  async function worker(queue, calendarClock = false) {
    const context = await browser.newContext({baseURL, deviceScaleFactor:1, locale:'ru-RU',
      timezoneId:'Europe/Samara', colorScheme:'light', reducedMotion:'reduce', serviceWorkers:'block'});
    // У календаря свои часы в seedCapture. Совпадает календарная дата,
    // но таймеры, анимации и PerformanceObserver работают в реальном времени.
    if (calendarClock) await context.clock.setFixedTime(new Date('2026-12-17T11:20:00+04:00'));
    await context.route('**/*', route => new URL(route.request().url()).origin === baseURL ?
      route.continue() : route.abort());
    if (lab) await context.addInitScript(() => {
      const data = window.lab = {lcp:null, cls:0, events:[], maxSession:0};
      let start, last;
      new PerformanceObserver(list => {
        for (const e of list.getEntries()) data.lcp = e.startTime;
      }).observe({type:'largest-contentful-paint', buffered:true});
      new PerformanceObserver(list => {
        for (const e of list.getEntries()) {
          if (e.hadRecentInput) continue;
          if (last == null || e.startTime - last >= 1000 || e.startTime - start >= 5000) {
            start = e.startTime; data.maxSession = 0;
          }
          last = e.startTime;
          data.maxSession += e.value;
          data.cls = Math.max(data.cls, data.maxSession);
        }
      }).observe({type:'layout-shift', buffered:true});
      new PerformanceObserver(list => {
        for (const e of list.getEntries()) if (e.interactionId) data.events.push(e.duration);
      }).observe({type:'event', durationThreshold:16, buffered:true});
    });
    while (queue.length) {
      const item = queue.shift();
      // Смена хеша в том же документе сохраняет LCP, CLS и тип устройства.
      const page = await context.newPage();
      page.setDefaultTimeout(3500);
      const {id, key, width, height, screen, title} = item;
      const expectedScreen = id === '069' ? 'settings:memory~guardrails' : screen;
      const entryScreen = id === '172' ? 'setup' : screen;
      const row = {key, screen, title, errors:[]};
      const fail = error => row.errors.push(error.message.slice(0,180));
      page.on('pageerror', fail);
      // Firefox: воспроизводим холодный старт. При первом расчёте прокрутки
      // вкладок шрифт ещё загружается. Снимок делаем только после fonts.ready.
      // В лабораторном прогоне не вмешиваемся в сетевые тайминги.
      let releaseFonts;
      if (!lab) {
        const ready = new Promise(resolve => { releaseFonts = resolve; });
        await page.route(/\.woff2(?:\?|$)/, async route => {
          await ready;
          await route.fallback();
        });
      }
      try {
        const login = id >= '169' && id <= '171';
        await page.setExtraHTTPHeaders(id==='172' ? {'X-Sema-Test-First-Run':'1'} : {});
        if (login) await page.route('**/api/auth/state', route=>route.fulfill({json:{
          rpId:'127.0.0.1', passkeys:id==='171'?0:1, local:true, setup:id==='171', phrase:id==='170'
        }}));
        await page.setViewportSize({width, height:lab ? (width === 390 ? 844 : 920) : height});
        await page.goto(login ? '/login' : '/#screen=' + encodeURIComponent(entryScreen), {waitUntil:'domcontentloaded',timeout:12000});
        if (login) {
          if (id==='170') await page.locator('#phraseShow').click();
          await page.locator({'169':'#go','170':'#phraseBox','171':'#setupBox'}[id]).waitFor();
        } else if (id==='172') {
          const wizard = page.locator('#screen[data-content-parity="setup"]');
          await wizard.getByRole('heading',{name:'Здравствуйте. Давайте познакомимся',exact:true}).waitFor();
          await wizard.locator('#wz-setup-1.open').getByRole('button',{name:'Подключить',exact:true}).waitFor();
          await wizard.locator('#wz-setup-2.next').getByText('Модель',{exact:true}).waitFor();
        } else {
          await page.waitForFunction(s => document.querySelector('#screen')?.dataset.screen === s, expectedScreen);
          if (isCalendar(item)) {
            // Стабильная серверная заглушка ещё не подтверждает загрузку сетки или формы.
            await page.locator('#screen.calendar-enhanced > .calendar-parity.cp-ready').waitFor();
          }
          if (id === '069') {
            const guardrails = page.locator('#screen[data-screen="settings:memory~guardrails"]');
            await guardrails.getByRole('tab',{name:'Guardrails',exact:true,selected:true}).waitFor();
            await guardrails.getByRole('heading',{name:'Правила памяти',exact:true}).waitFor();
            await guardrails.locator('form').filter({
              has:page.getByRole('heading',{name:'Добавить маску секрета',exact:true}),
            }).locator('input[name="value"]').waitFor();
          }
        }
        releaseFonts?.();
        if (id === '053' || id === '054') {
          // В Docker --network none Chromium считает даже доступный loopback отключённым.
          if (lab && new URL(baseURL).hostname === '127.0.0.1' && !await page.evaluate(()=>navigator.onLine)) {
            const health = await page.request.get('/api/health');
            if (!health.ok()) throw Error('Тестовый сервер недоступен');
            await page.evaluate(()=>Object.defineProperty(navigator,'onLine',{get:()=>true}));
            row.loopbackOnline = true;
          }
          const action = id === '053' ? 'new_task_form' : 'edit_task_form';
          await page.locator('button[hx-vals*="' + action + '"]').first().click();
          await page.locator('.form-title').filter({hasText:title}).first().waitFor();
        }
        const state = await page.evaluate(async () => {
          await document.fonts.ready;
          await Promise.all([...document.images].filter(i=>i.loading!=='lazy').map(i=>i.decode().catch(()=>{})));
          await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve())));
          const root = document.querySelector('#screen') || document.querySelector('.card');
          return {heading:root.querySelector('h1')?.innerText, actual:root.dataset.screen,
            overflow:document.documentElement.scrollWidth-innerWidth,
            alerts:[...root.querySelectorAll('[role=alert],.not-saved,.field-error')].filter(e=>e.getClientRects().length).map(e=>e.innerText.trim()).filter(Boolean)};
        });
        Object.assign(row,state);
        checkModule(id, state.heading);
        if ((expectedScreen && state.actual !== expectedScreen) || !state.heading || state.overflow>0) throw Error('Проверить содержимое и ширину');
        if (lab) {
          await page.waitForTimeout(450);
          await page.keyboard.press('Tab');
          await page.waitForTimeout(250);
          row.metrics = await page.evaluate(()=>window.lab);
          if (!row.metrics.lcp || row.metrics.lcp>2500 || row.metrics.cls>0.1 || row.metrics.events.some(v=>v>200))
            throw Error('Метрика отсутствует или вышла за порог');
        } else {
          await page.evaluate(async () => {
            await Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations !== Infinity).map(a=>a.finished.catch(()=>{})));
          });
          const snap = () => page.screenshot({animations:'disabled',caret:'hide',scale:'css',timeout:7000});
          const a = await snap();
          const b = await snap();
          if (!a.equals(b)) throw Error('Кадры нестабильны');
          await fs.writeFile(path.join(out,key+'.png'),b);
        }
        // После снимка проверяем перестроение того же документа без перезагрузки.
        if (process.env.SEMA_RESIZE === '1') {
          row.widths = [];
          for (const w of item.profile==='mobile'?[320,360,600,768]:[820,1024,1280,1920]) {
            await page.setViewportSize({width:w,height:820});
            const issues=await page.evaluate(async ()=>{
              await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
              const bad=[];
              if(document.documentElement.scrollWidth>innerWidth)bad.push('document');
              for(const e of document.querySelectorAll('#screen .header h1,#screen .header button,#screen .header .row-menu > summary,#screen .form-title,#screen .controls input:not([type=hidden]),#screen textarea')){
                const r=e.getBoundingClientRect();
                if(!e.checkVisibility()||!r.width||!r.height||e.closest('.segments,.hscroll,table,[hidden]'))continue;
                if(r.x< -1||r.right>innerWidth+1)bad.push([e.className,e.textContent.slice(0,20),r.x,r.right]);
              }
              return bad;
            });
            row.widths.push(w);
            if(issues.length)row.errors.push(w+" px · "+JSON.stringify(issues));
          }
        }
      } catch(e) {
        row.current = await page.locator('h1').first().textContent({timeout:300}).catch(()=>null);
        fail(e);
      }
      finally {
        releaseFonts?.();
        if (id==='053'||id==='054') {
          const cancel=page.getByRole('button',{name:'Отмена',exact:true}).first();
          if (await cancel.isVisible()) {
            await cancel.press('Enter').catch(fail);
            await page.locator('.form-title').first().waitFor({state:'hidden'}).catch(fail);
          }
        }
        await page.close();
        page.off('pageerror', fail);
        rows.push(row);
        await fs.appendFile(path.join(out,'results.jsonl'),JSON.stringify(row)+'\n');
      }
    }
    await context.close();
  }
  const {history, unread, beforeForumTasks, forum, normal, tasks} = captureGroups(queue);
  const parallel = async batch => {
    if (lab) return worker(batch);
    // Не переносим дату календаря в почту, чаты и прочие разделы.
    const calendar = batch.filter(isCalendar);
    if (calendar.length) await worker(calendar, true);
    const rest = batch.filter(item => !isCalendar(item));
    await Promise.all(Array.from({length:3},()=>worker(rest)));
  };
  await worker(history);
  await parallel(unread);
  await worker(beforeForumTasks);
  await worker(forum);
  await parallel(normal);
  // Формы задач разделяют состояние между запросами одного тестового сервера.
  await worker(tasks);
  const failures = rows.filter(r=>r.errors.length);
  console.log('Кадров',rows.length,'ошибок',failures.length);
  if (failures.length) throw Error('См. results.jsonl');
});
