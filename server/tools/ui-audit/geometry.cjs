const {test, expect} = require('@playwright/test');
const {pages} = require('./screens.json');
const integrationRules = pages.find(p => p.id === '142').screen;
const integrationName = decodeURIComponent(pages.find(p => p.id === '141').screen.split('@')[1]);

test('039 и 040 · на телефоне вкладки календаря и действия занимают разные строки', async ({page}) => {
  await page.setViewportSize({width:390,height:844});
  const bounds = locator => locator.evaluate(el => {
    const {x,y,width,height} = el.getBoundingClientRect();
    return {x:Math.round(x),y:Math.round(y),width:Math.round(width),height:Math.round(height)};
  });
  const calendarAPI = url => url.pathname === '/api/pwa/calendar';
  await page.route(calendarAPI, route => route.fulfill({status:503,body:'Календарь временно недоступен'}));
  try {
    await page.goto('/#screen=calendar%3Amonth~2026-12-17');
    const root = page.locator('#screen[data-screen="calendar:month~2026-12-17"]');
    await expect(root.locator('.calendar-parity.cp-fallback')).toBeVisible();
    const tabs = root.locator('.header .tabs-bar .segments');
    const create = root.locator('.header .controls .primary');
    await expect(tabs.locator('.segment')).toHaveCount(2);
    await expect(create).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    expect.soft(await tabs.evaluate(el => el.scrollWidth-el.clientWidth)).toBe(0);
    const strip = await bounds(tabs);
    expect.soft([strip.x,strip.width]).toEqual([16,140]);
    expect.soft((await bounds(create)).y).toBeGreaterThanOrEqual(strip.y+strip.height);
    const grid = root.locator('#feed .calendar-grid');
    const {x,width} = await bounds(grid);
    expect.soft([x,width]).toEqual([16,358]);
    const days = await grid.locator('.calendar-day').evaluateAll(nodes => [...new Set(nodes.map(day => Math.round(day.getBoundingClientRect().x)))].sort((a,b) => a-b));
    expect.soft(days).toEqual([18,69,120,171,223,274,325]);
    await create.click({trial:true});
  } finally {
    await page.unroute(calendarAPI);
  }
  for (const screen of ['calendar', 'calendar:month~2026-12-17']) {
    const month = screen.startsWith('calendar:month');
    await page.goto("about:blank");
    await page.goto('/#screen='+encodeURIComponent(screen));
    const root = page.locator('#screen[data-screen="'+screen+'"]');
    const calendar = root.locator('.calendar-parity.cp-ready');
    const toolbar = calendar.locator('.cp-toolbar');
    await expect(toolbar).toBeVisible();
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations !== Infinity).map(a=>a.finished.catch(()=>{})));
    });
    const modes = toolbar.locator('.cp-modes');
    const create = calendar.getByRole('button', {name:'Подробнее',exact:true});
    const settings = toolbar.getByLabel('Другие действия календаря', {exact:true});
    const list = toolbar.getByRole('button', {name:'Список',exact:true});
    const changeMode = modes.getByRole('link', {name:month?'Неделя':'Месяц',exact:true});
    const header = await bounds(root.locator('.header'));
    const bar = await bounds(toolbar);
    const period = await bounds(toolbar.locator('.cp-period'));
    const tabs = await bounds(modes);
    const actions = await bounds(toolbar.locator('.cp-tools'));
    const quick = toolbar.locator('.cp-menu-items .cp-quick-row');
    const clientWidth = await calendar.evaluate(el => el.clientWidth);
    const gutter = await modes.evaluate(el => el.offsetHeight-el.clientHeight-2);
    expect.soft((await bounds(calendar)).width).toBe(390);
    expect.soft([bar.x,bar.y,bar.width]).toEqual([8,header.y+header.height+8,clientWidth-16]);
    expect.soft([tabs.x,tabs.width,tabs.height]).toEqual([8,clientWidth-16,50+gutter]);
    expect.soft(tabs.y-period.y-period.height).toBe(8);
    expect.soft(actions.y).toBe(period.y);
    expect.soft(actions.x-period.x-period.width).toBe(6);
    await expect(quick).toBeHidden();
    expect.soft(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);

    const grid = calendar.locator(month?'.cp-month':'.cp-day-head');
    const area = await bounds(grid);
    expect.soft([area.x,area.width,area.y]).toEqual([0,clientWidth,tabs.y+tabs.height+9]);
    const headers = grid.locator(month?':scope > span':':scope > :not(:first-child)');
    await expect(headers).toHaveCount(7);
    const columns = await headers.evaluateAll(nodes => nodes.map(node => {
      const {x,width} = node.getBoundingClientRect();
      return [Math.round(x),Math.round(width)];
    }));
    // На телефоне неделя занимает всю ширину, шкала времени занимает 44 px.
    const dayWidth = (clientWidth - (month ? 8 : 44)) / 7;
    expect.soft(columns).toEqual(Array.from({length:7}, (_,i) => [
      Math.round(month ? 1+i*(dayWidth+1) : 44+i*dayWidth), Math.round(dayWidth)
    ]));
    if (month) await expect(grid.locator('.cp-date > a[href*="calendar%3Aweek~"]')).toHaveCount(31);
    else {
      expect.soft(area.height).toBe(48);
      await expect(calendar.locator('.cp-timed .cp-hour-column')).toHaveCount(7);
    }

    for (const control of [changeMode,settings,list,create]) {
      if (control === list) {
        await settings.click();
        await expect(quick).toBeVisible();
      }
      await expect(control).toBeVisible();
      const size = await bounds(control);
      expect.soft(size.height).toBeGreaterThanOrEqual(44);
      expect.soft(size.width).toBeGreaterThanOrEqual(44);
      await control.click({trial:true});
    }
    if (month) {
      await expect(changeMode).toHaveAttribute('href', '#screen=calendar%3Aseven~2026-12-17');
      await create.click();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen', 'calendar:new~2026-12-17');
      await expect(page.locator('.cp-detail form input[name=title]')).toBeVisible();
    } else {
      await settings.click();
      await changeMode.click();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen', 'calendar:month');
      await expect(page.locator('.calendar-parity .cp-month')).toBeVisible();
    }
  }
});

test('001 и 002 · поиск не сужается до ширины иконки рядом с фильтром', async ({page}) => {
  for (const screen of ['ask','chats']) {
    await page.setViewportSize({width:390,height:844});
    await page.goto("about:blank");
    await page.goto('/#screen='+screen);
    const root = page.locator('#screen[data-screen="'+screen+'"]');
    await root.locator('.filters-bar .search').waitFor();
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations !== Infinity).map(a=>a.finished.catch(()=>{})));
    });
    const search = await root.locator('.filters-bar .search').boundingBox();
    const tabs = await root.locator('.filters-bar .segments').boundingBox();
    const action = await root.locator('.header .controls .primary').boundingBox();
    expect.soft(search).toEqual({x:18,y:86,width:354,height:44});
    expect.soft(tabs.y).toBe(140);
    expect.soft(action).toEqual({x:16,y:35,width:87.75,height:44});
  }
});

test('142 · пояснение к правилам доступа видно полностью', async ({page}) => {
  const screen = integrationRules;
  for (const width of [1440,390]) {
    await page.setViewportSize({width,height:920});
    await page.goto('/#screen='+encodeURIComponent(screen));
    const text = page.locator('#screen .row .caption').filter({hasText:'не подошло ни одно правило'}).first();
    await text.waitFor({timeout:5000});
    await page.evaluate(()=>document.fonts.ready);
    expect.soft(await text.evaluate(t=>t.scrollHeight-t.clientHeight), 'скрытая высота при ширине '+width).toBe(0);
  }
});

test('Шапка Desk · рельс 52 px, разделы настроек 248 px, панель календаря 288 px', async ({page}) => {
  await page.setViewportSize({width:1440,height:920});
  for (const [screen,x,y,size='20px'] of [['health',80,18,'28px'],['settings:storages@local',328,46],[integrationRules,328,46]]) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const head=page.locator('#screen[data-screen="'+screen+'"] .header h1');
    await head.waitFor();
    await page.evaluate(()=>document.fonts.ready);
    const props=await head.evaluate(h=>{
      const {x,y,height}=h.getBoundingClientRect();
      return {x,y,height:Math.round(height),size:getComputedStyle(h).fontSize};
    });
    expect.soft(props,screen).toEqual({x,y,height:screen==='health'?31:26,size});
    if (screen==='health') expect.soft((await page.locator('#screen .header .label').boundingBox()).y).toBe(53);
    else expect.soft((await page.locator('#panel.sections').boundingBox()).width,screen).toBe(248);
  }
  await page.goto('/#screen=calendar');
  const calendar=page.locator('#screen.calendar-enhanced');
  await expect(calendar.locator('.cp-month-title')).toBeVisible();
  await page.evaluate(()=>document.fonts.ready);
  expect(await calendar.locator('.cp-toolbar').boundingBox()).toEqual({x:354,y:12,width:1072,height:32});
  await expect(calendar.locator('.cp-month-title')).toHaveCSS('font-size','19px');
  expect((await calendar.locator('.cp-main').boundingBox()).x).toBe(340);
  expect(Math.round((await calendar.locator('.cp-day-head').boundingBox()).y)).toBe(90);
});

test('137 · локальное хранилище в одноразовом контейнере имеет стабильный путь', async ({page}) => {
  test.skip(process.env.SEMA_CAPTURE_STORAGE !== 'isolated');
  await page.setViewportSize({width:1440,height:920});
  await page.goto('/#screen=settings%3Astorages%40local');
  const storage=page.locator('#sec-entity .caption').first();
  await expect(storage).toContainText('папка сервера /data/files',{timeout:3000});
});

test('013–018 и 033–035 · у редактора письма правильный заголовок и ширина', async ({page}) => {
  const cases={'013':'Новое письмо','014':'Ответить','015':'Ответить всем','016':'Пересылка',
    '018':'Черновик','033':'Ответить','034':'Ответить всем','035':'Пересылка'};
  for (const {id,screen} of require('./screens.json').pages.filter(p=>cases[p.id])) {
    await page.setViewportSize({width:1440,height:920});
    await page.goto('/#screen='+encodeURIComponent(screen));
    const root=page.locator('#screen[data-screen="'+screen+'"]');
    const form=root.locator('form[data-mail-compose]');
    await form.waitFor({timeout:8000});
    await page.evaluate(()=>document.fonts.ready);
    expect.soft(await root.locator('.header h1').innerText(),id).toBe(cases[id]);
    const box=await form.boundingBox();
    expect.soft([box.x,box.width],id).toEqual([308,1112]);
    expect.soft((await form.locator('[name=to]').boundingBox()).x,id).toBe(491);
    const body=await form.locator('[name=body]').boundingBox();
    expect.soft([body.x,body.width,Math.round(body.height)],id).toEqual([323,1082,322]);
  }
});

test('089 · последствия настроек почты видны сразу и сворачиваются с клавиатуры', async ({page})=>{
  for (const width of [1440,390]) {
    await page.setViewportSize({width,height:920});
    await page.goto('about:blank');
    await page.goto('/#screen=settings%3Amail~common');
    const hint=page.locator('.setting-hint').filter({hasText:'из его архива'}).first();
    await hint.waitFor({timeout:4000});
    await page.evaluate(()=>document.fonts.ready);
    const open=await hint.evaluate(e=>[e.getAttribute('aria-expanded'),e.clientHeight,e.scrollHeight]);
    expect.soft(open[0]).toBe('true');
    expect.soft(open[1]).toBeGreaterThanOrEqual(open[2]);
    await hint.press('Enter');
    expect.soft(await hint.getAttribute('aria-expanded')).toBe('false');
    await hint.press('Space');
    expect.soft(await hint.getAttribute('aria-expanded')).toBe('true');
  }
});

test('120–121, 141–143 · в заголовке полное имя модели и подключения', async ({page})=>{
  const names={'120':'Qwen 3','121':'OpenRouter · Qwen 3','141':integrationName,'142':integrationName,'143':integrationName};
  for(const {id,screen} of require('./screens.json').pages.filter(p=>names[p.id])) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const head=page.locator('#screen[data-screen="'+screen+'"] .header h1');
    await head.waitFor({timeout:4000});
    expect.soft(await head.innerText(),id).toBe(names[id]);
  }
});

test('От кого · виден адрес, значение для сохранения остаётся ключом ящика', async ({page})=>{
  for (const width of [1440,390]) {
    await page.setViewportSize({width,height:920});
    await page.goto('/#screen=mail-client%3Areply~2');
    const from = page.locator('form[data-mail-compose] select[name=account]');
    await from.waitFor();
    expect.soft(await from.locator('option:checked').innerText()).toBe('проба · demo@example.org');
    expect.soft(await from.inputValue()).toBe('проба');
  }
});

test('Настройки · мобильные пояснения к правилам, модели, файлам и сети не обрезаны', async ({page})=>{
  const examples={'105':'words:не хватает средств','119':'Без ключа модель','136':'файл старше','154':'с самого сервера'};
  await page.setViewportSize({width:390,height:844});
  for (const {id,screen} of require('./screens.json').pages.filter(p=>examples[p.id])) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const caption=page.locator('#screen[data-screen="'+screen+'"] .row .caption').filter({hasText:examples[id]}).first();
    await caption.waitFor({timeout:4000});
    await page.evaluate(()=>document.fonts.ready);
    const dims=await caption.evaluate(el=>{
      const r=document.createRange();
      r.selectNodeContents(el);
      return [el.offsetHeight,Math.round(r.getBoundingClientRect().height),getComputedStyle(el).overflow];
    });
    expect.soft(dims[0],id).toBeGreaterThanOrEqual(dims[1]);
    expect.soft(dims[2],id).toBe('visible');
  }
});

test('Почта · при изменении ширины действия доступны без прокрутки шапки', async ({page}) => {
  for (const screen of ['inbox','inbox@проба','msg:6','msg:5']) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const header=page.locator('#screen[data-screen="'+screen+'"] .header .controls');
    await header.waitFor();
    await page.evaluate(()=>document.fonts.ready);
    for(const width of [320,360,390,430,600,720,768,820,1024,1280,1440,1920]){
      await page.setViewportSize({width,height:844});
      await page.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
      const overflow=await header.evaluate(h=>Math.max(h.scrollWidth-h.clientWidth,document.documentElement.scrollWidth-innerWidth));
      expect.soft(overflow,screen+' '+width).toBe(0);
    }
  }
});

test('Нижняя панель · «Меню» выделено только вне закреплённых разделов', async ({page}) => {
  for (const width of [320,390,600]) {
    await page.setViewportSize({width,height:844});
    for (const screen of ['settings','health','calendar','inbox','tasks','tasks:personal~wiki']) {
      await page.goto('/#screen='+screen);
      await page.locator('#screen[data-screen="'+screen+'"]').waitFor();
      const active = await page.locator('#tabbar .tab').evaluateAll(tabs => tabs
        .filter(t => getComputedStyle(t).backgroundColor !== 'rgba(0, 0, 0, 0)')
        .map(t => t.querySelector('.tab-name').innerText));
      expect.soft(active,screen+' '+width).toEqual([{calendar:'Календарь', inbox:'Почта', 'tasks:personal~wiki':'Вики'}[screen] || 'Меню']);
    }
  }
});

test('098 · кнопка получения QR совпадает с макетом и остаётся доступной на узком экране', async ({page}) => {
  await page.setViewportSize({width:390,height:844});
  await page.goto('/#screen=settings:wechat');
  const qr=page.getByRole('button',{name:'Получить QR',exact:true});
  await qr.waitFor();
  await page.evaluate(()=>document.fonts.ready);
  expect.soft(await qr.boundingBox()).toEqual({x:264,y:279,width:91,height:44});
  for (const width of [320,360,430,600]) {
    await page.setViewportSize({width,height:844});
    const box=await qr.boundingBox();
    expect(box.x+box.width).toBeLessThanOrEqual(width-16);
    expect(await qr.evaluate(el=>el.scrollWidth<=el.clientWidth)).toBe(true);
    await qr.click({trial:true});
  }
});

test('П01 и П12 · длинное имя не вытесняет время, меню закреплено внизу', async ({page}) => {
  for (const width of [1440, 390, 320, 768]) {
    await page.setViewportSize({width, height:844});
    await page.goto('about:blank');
    await page.goto('/#screen=inbox');
    await expect(page.locator('#screen')).toHaveAttribute('data-screen','inbox');
    if (width <= 720) await expect(page.locator('#middle.mail-index > #panel.mail')).toBeVisible();
    const row = page.locator('#panel.mail .letter:not([hidden])')
      .filter({has:page.locator('.letter-time',{hasText:/^\d{2}:\d{2}$/})}).first();
    await expect(row.locator('.letter-name .title')).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const layout = await row.evaluate(el => {
      const sender = el.querySelector('.letter-name .title');
      const clock = el.querySelector('.letter-time');
      sender.textContent = 'ДлинноеИмя'.repeat(30);
      const a = sender.getBoundingClientRect();
      const b = clock.getBoundingClientRect();
      return {senderWidth:a.width, gap:b.left-a.right, offset:Math.abs(a.y-b.y),
        right:b.right, time:clock.textContent, clipped:clock.scrollWidth>clock.clientWidth};
    });
    expect(layout.senderWidth, String(width)).toBeGreaterThan(0);
    expect(layout.gap).toBeGreaterThanOrEqual(0);
    expect(layout.offset).toBeLessThan(5);
    expect(layout.right).toBeLessThanOrEqual(width);
    expect(layout.time).toMatch(/^\d{2}:\d{2}$/);
    expect(layout.clipped).toBe(false);
    expect((await row.locator('.letter-avatar').boundingBox()).width).toBe(32);
    expect((await row.locator('.item').boundingBox()).height).toBeGreaterThanOrEqual(width<=720?78:88);
    if (width <= 390) {
      const bar = page.locator('#tabbar');
      await expect(bar).toBeVisible();
      const bounds = await bar.boundingBox();
      expect(bounds.y+bounds.height).toBe(844);
    }
  }
});

test('П01 · переходы в списке, сужение окна и возврат в выбранный ящик', async ({page}) => {
  await page.setViewportSize({width:1440, height:920});
  page.setDefaultTimeout(5000);
  const address = 'inbox@owner@example.org';
  await page.goto('/#screen='+encodeURIComponent(address));
  const screen = page.locator('#screen');
  const list = page.locator('#panel.mail');
  const first = list.locator('.letter:visible button.item').first();
  const firstRequest = await first.getAttribute('hx-get');
  const target = new URL(firstRequest, 'http://fixture.invalid').searchParams.get('screen');
  await first.click();
  await expect(screen).toHaveAttribute('data-screen', target);
  await expect(list).toBeVisible();
  await expect(list.locator('[aria-current]')).toHaveAttribute('hx-get',firstRequest);
  await expect(list).toHaveAttribute('data-mail-folder',address);
  await expect(page.locator('#desk-mail-folders').getByRole('link',{name:'Все папки'})).toHaveAttribute('hx-get','/ui?screen=mail-client%3Afolders');
  const next = list.locator('.letter:visible button.item:not([aria-current])').first();
  const nextRequest = await next.getAttribute('hx-get');
  const nextTarget = new URL(nextRequest, 'http://fixture.invalid').searchParams.get('screen');
  await next.press('Enter');
  await expect(screen).toHaveAttribute('data-screen',nextTarget);
  await expect(list.locator('[aria-current]')).toHaveAttribute('hx-get',nextRequest);
  for (const width of [1440, 1200, 768, 390, 320, 390]) {
    await page.setViewportSize({width,height:844});
    await expect(screen).toBeVisible();
    if (width >= 1200) await expect(list).toBeVisible();
    else {
      await expect(list).toBeHidden();
      await screen.locator('.panel-picker').click();
      await expect(list).toBeVisible();
      await expect(list.locator('[aria-current]')).toHaveAttribute('hx-get',nextRequest);
      await page.keyboard.press('Escape');
      await expect(list).toBeHidden();
    }
    expect(await screen.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth)).toBe(true);
    if (width >= 1200) {
      const rail = await list.boundingBox();
      expect(rail.x + rail.width).toBeLessThanOrEqual((await screen.boundingBox()).x);
    }
  }
  await expect(screen).toHaveAttribute('data-screen',nextTarget);
  await screen.locator('.header .controls .row-menu > summary').click();
  await screen.getByRole('button',{name:'К списку писем',exact:true}).click();
  await expect(screen).toHaveAttribute('data-screen',address);
  await expect(list).toHaveAttribute('data-mail-folder',address);
  await expect(list.locator('[aria-current]')).toHaveCount(0);
});

test('028–032 · названия почтовых вкладок и команды не перекрываются в папке и письме', async ({page}) => {
  for (const id of ['028','029','030','031','032']) {
    const address = pages.find(p => p.id === id).screen;
    await page.setViewportSize({width:390,height:844});
    await page.goto('/#screen='+encodeURIComponent(address));
    const screen = page.locator('#screen');
    await expect(screen).toHaveAttribute('data-screen',address);
    await expect(page.locator('#tabbar .tab.selected .tab-name')).toHaveText('Почта');
    const tabs = screen.locator('.mail-folder-tabs');
    await expect(tabs.locator('[aria-selected="true"]')).toHaveText('Папки');
    if (address.startsWith('mail-client:folder~')) {
      await expect(page.locator('#panel.mail')).toHaveAttribute('data-mail-folder',address);
    }
    // При смене хеша новый #screen уже существует, но ещё сдвигается
    // на 28 px. Проверяем координаты после завершения перехода.
    await screen.evaluate(async el => {
      await document.fonts.ready;
      await Promise.all(el.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity)
        .map(a => a.finished.catch(() => {})));
    });
    for (const width of [390,320,430]) {
      await page.setViewportSize({width,height:844});
      const strip = await tabs.locator('.segments').boundingBox();
      const actions = await screen.locator(':scope > .header > .controls').boundingBox();
      expect(strip.y + strip.height, id+' · '+width).toBeLessThanOrEqual(actions.y + 0.5);
      expect(strip.x, id+' · '+width).toBeGreaterThanOrEqual(0);
      expect(strip.x + strip.width, id+' · '+width).toBeLessThanOrEqual(width);
      const labels = await tabs.getByRole('tab').evaluateAll(nodes => nodes.map(n => ({
        text:n.textContent.trim(), clipped:n.scrollWidth > n.clientWidth + 1
      })));
      expect(labels.map(x => x.text)).toEqual(['Письма','Папки','Черновики','Отправленные']);
      expect(labels.filter(x => x.clipped)).toEqual([]);
    }
  }
});

test('021 и 022 · вкладка отправителей не сдвигается после загрузки шрифта', async ({browser,baseURL}) => {
  for (const screen of ['senders','senders@проба']) {
    const page = await browser.newPage({baseURL, viewport:{width:390,height:844},serviceWorkers:'block'});
    let release;
    const fonts = new Promise(resolve => { release = resolve; });
    try {
      await page.route(/\.woff2/, async route => { await fonts; await route.continue(); });
      await page.goto('/#screen='+encodeURIComponent(screen), {waitUntil:'domcontentloaded'});
      const tab = page.locator('#screen[data-screen="'+screen+'"] .tabs-bar .segment.selected');
      await expect(tab).toBeVisible();
      const before = await tab.boundingBox();
      release();
      await page.evaluate(async () => {
        await document.fonts.ready;
        window.dispatchEvent(new Event('resize'));
      });
      const after = await tab.boundingBox();
      expect(Math.round(after.x)).toBe(Math.round(before.x));
      expect(Math.round(after.x)).toBe(39);
      expect(await tab.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    } finally {
      release();
      await page.close();
    }
  }
});

test('091–095 и 107 · подписи вкладок почты и режимов расшифровки не перекрываются', async ({page}) => {
  for (const id of ['091','092','093','094','095','107']) {
    const address = pages.find(p => p.id === id).screen;
    await page.setViewportSize({width:390,height:844});
    await page.goto('/#screen='+encodeURIComponent(address));
    const screen = page.locator('#screen');
    await expect(screen).toHaveAttribute('data-screen',address);
    // У ролей четыре вкладки. Пять вариантов расшифровки видны
    // только после раскрытия параметров распознавания речи.
    const speech = screen.locator('details[data-role-preferences]').filter({
      has: page.locator('[role="radiogroup"][aria-label="Аудиофайлы"]')
    });
    if (id === '107') {
      await expect(speech).toHaveCount(1);
      if (!await speech.evaluate(el => el.open)) await speech.locator('summary').first().click();
      await expect(speech).toHaveJSProperty('open',true);
    }
    await page.evaluate(() => document.fonts.ready);
    for (const width of [390,320]) {
      await page.setViewportSize({width,height:844});
      if (id === '107') {
        await expect(speech.locator('.field-segments > .segment:visible')).toHaveCount(5);
        await expect(screen.locator('.subtabs-bar [role="tab"]:visible')).toHaveCount(5);
      }
      const tabs = screen.locator('.segments > .segment:visible');
      const sizes = await tabs.evaluateAll(items => items.map(el => [el.clientWidth, el.scrollWidth]));
      expect(sizes.length,id+' · '+width).toBeGreaterThanOrEqual(id === '107' ? 10 : 7);
      expect(sizes.filter(([width,required]) => required > width + 1),id+' · '+width).toEqual([]);
    }
  }
});

test('П01 · письма видны при входе до разбора спама, без открытия переписки', async ({page}) => {
  const requests = [];
  page.on('request', r => {
    const target = new URL(r.url()).searchParams.get('screen') || '';
    if (/^(msg:|mail-client:received~)/.test(target)) requests.push(r.url());
  });
  const address = 'inbox@owner@example.org';
  await page.setViewportSize({width:1910,height:800});
  await page.goto('/#screen='+encodeURIComponent(address));
  const screen = page.locator('#screen');
  const list = page.locator('#panel.mail');
  const first = list.locator('.letter:not([hidden]) button.item').filter({hasText:'Анна Ковалёва'}).first();
  const review = list.locator('details[data-mail-spam-review]');
  await expect(screen.locator('.letter-empty')).toHaveText('Письмо не выбрано');
  await expect(first.locator('.letter-preview')).toContainText('Грузчики могут');
  await expect(review.locator('summary').first()).toContainText('Похоже на спам');
  for (const width of [1910,1440,1200,1199,768,390,320,1440]) {
    await page.setViewportSize({width,height:800});
    if (width <= 720) await expect(screen.locator('.panel-picker')).toBeHidden();
    await expect(first).toBeInViewport();
    await expect(review).toHaveJSProperty('open',false);
    if (width <= 390) await expect(page.locator('#tabbar .tab.selected .tab-name')).toHaveText('Почта');
    expect(await list.evaluate(el => el.scrollWidth <= el.clientWidth),String(width)).toBe(true);
    if (width <= 720) {
      await page.keyboard.press('Escape');
      // Почта теперь открывается списком, без выдвижной панели.
      await expect(list).toBeVisible();
    }
    if (width>=1200) {
      const rail=await list.boundingBox();
      expect(rail.x+rail.width).toBeLessThanOrEqual((await screen.boundingBox()).x);
    }
  }
  const summary=review.locator(':scope > summary');
  const batch=review.getByRole('button',{name:'Подтвердить все, кроме отмеченных',exact:true,includeHidden:true});
  await expect(batch).toHaveCount(1);
  await expect(batch).toBeHidden();
  await summary.press('Enter');
  await expect(batch).toBeVisible();
  await expect(batch).toHaveAttribute('hx-vals', /"target":"\$except:owner@example\.org"/);
  expect(await review.locator('.section-card .row-wrap').count()).toBeGreaterThan(0);
  expect(requests).toEqual([]);
  const firstRequest = await first.getAttribute('hx-get');
  const target = new URL(firstRequest, 'http://fixture.invalid').searchParams.get('screen');
  await first.click();
  await expect(screen).toHaveAttribute('data-screen',target);
  await expect(list.locator('[aria-current]')).toHaveAttribute('hx-get',firstRequest);
  await screen.locator('.header .controls .row-menu > summary').click();
  await screen.getByRole('button',{name:'К списку писем',exact:true}).click();
  await expect(screen).toHaveAttribute('data-screen',address);
  await expect(batch).toBeVisible();
});

test.describe('Телефон · сенсорный ввод', () => {
  test.use({hasTouch:true});
  test('Порядок разделов, переходы и уведомления', async ({page}) => {
    for (const width of [320,390,720]) {
      await page.setViewportSize({width,height:844});
      await page.goto('/#screen=inbox');
      await expect(page.locator('#tabbar .tab-name')).toHaveText(['Меню','Почта','Календарь','Вики','Чаты']);
      const bell=page.locator('.header .phone-bell');
      await expect(bell).toBeVisible();
      await page.locator('#tabbar .tab').filter({hasText:'Календарь'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','calendar');
      await expect(bell).toHaveCSS('width','44px');
      await expect(bell).toHaveCSS('height','44px');
      await bell.press('Enter');
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','notifications');
      await expect(bell).toHaveCount(0);
      await page.locator('#tabbar .tab').filter({hasText:'Вики'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','tasks:personal~wiki');
      await page.locator('#tabbar .tab').filter({hasText:'Чаты'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','ask');
      await page.locator('#tabbar .tab').filter({hasText:'Почта'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','inbox');
      await bell.tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','notifications');
      await page.locator('#tabbar .tab').filter({hasText:'Календарь'}).press('Enter');
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','calendar');
    }
    await page.setViewportSize({width:1280,height:844});
    await expect(page.locator('.phone-bell')).toBeHidden();
  });
});

test('Почта · разделитель сохраняет ширину и оставляет место письму', async ({page}) => {
  await page.setViewportSize({width:1440, height:920});
  page.setDefaultTimeout(5000);
  // Стенд геометрии добавляет два входящих. Подозрительные письма
  // находятся в закрытом разделе и не подходят для перехода к чтению.
  await page.goto('/#screen='+encodeURIComponent('inbox@owner@example.org'));
  const divider = page.getByRole('separator', {name:'Ширина списка писем'});
  const list = page.locator('#panel.mail');
  const screen = page.locator('#screen');
  const open = async () => {
    await list.locator('.letter:visible button.item').filter({hasText:'Анна Ковалёва'}).first().click();
    await expect(list.locator('[aria-current]')).toBeVisible();
  };
  await expect(list).toBeVisible();
  await expect(divider).toHaveAttribute('aria-controls','panel');
  const width = () => list.evaluate(el => el.offsetWidth);
  await divider.press('Home');
  await expect.poll(width).toBe(248);
  await divider.press('Enter');
  await open();
  const initial = await width();
  await divider.press('ArrowRight');
  await expect.poll(width).toBe(initial + 12);
  const box = await divider.boundingBox();
  const panel = await list.boundingBox();
  await page.mouse.move(box.x + box.width/2, box.y + 100);
  await page.mouse.down();
  await page.mouse.move(panel.x + panel.width + 80, box.y + 100, {steps:5});
  await page.mouse.up();
  await expect.poll(width).toBe(initial + 92);
  await screen.locator('.header .controls .row-menu > summary').click();
  await screen.getByRole('button',{name:'К списку писем',exact:true}).click();
  await open();
  await expect.poll(width).toBe(initial + 92);
  await divider.press('End');
  await page.setViewportSize({width:1200, height:800});
  await expect.poll(() => screen.evaluate(el => el.offsetWidth)).toBeGreaterThanOrEqual(320);
  await divider.press('Enter');
  await page.setViewportSize({width:1440, height:920});
  await expect.poll(width).toBe(initial);
  await expect.poll(() => screen.evaluate(el => el.offsetWidth)).toBeGreaterThanOrEqual(420);
  await page.setViewportSize({width:390, height:844});
  await expect(divider).toBeHidden();
  await expect(list).toBeHidden();
  await expect(screen.locator('.panel-picker')).toBeVisible();
});
