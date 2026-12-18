const {test, expect} = require('@playwright/test');

test('039 и 040 · на телефоне вкладки календаря и действия занимают разные строки', async ({page}) => {
  for (const screen of ['calendar', 'calendar:month~2026-12-17']) {
    await page.setViewportSize({width:390,height:844});
    await page.goto("about:blank");
    await page.goto('/#screen='+encodeURIComponent(screen));
    const header = page.locator('#screen[data-screen="'+screen+'"] .header');
    await header.waitFor();
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations !== Infinity).map(a=>a.finished.catch(()=>{})));
    });
    const strip = header.locator(".tabs-bar .segments");
    expect(await strip.evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
    expect.soft(await strip.boundingBox()).toEqual({x:16,y:53,width:140,height:40});
    expect.soft(await strip.locator('.segment').first().boundingBox()).toEqual({x:19,y:55,width:58,height:36});
    expect.soft(await strip.locator('.segment').nth(1).boundingBox()).toEqual({x:83,y:55,width:52,height:36});
    const grid = page.locator('.calendar-grid');
    expect.soft(await grid.boundingBox()).toEqual({x:16,y:162,width:358,height:screen==='calendar'?194:244});
    const days = await grid.locator('.calendar-day').evaluateAll(nodes=>nodes.map(node=>{
      const {x,right}=node.getBoundingClientRect();
      return [Math.round(x),Math.round(right)];
    }));
    for (const [left,right] of [[18,65],[69,116],[120,167],[171,218],[223,270],[274,321],[325,372]]) {
      expect.soft(days).toContainEqual([left,right]);
    }
    const tabs = await header.locator('.tabs-bar').boundingBox();
    const button = await header.locator('.controls .primary').boundingBox();
    expect(button.y).toBeGreaterThanOrEqual(tabs.y+tabs.height);
    expect(button.x).toBe(166);
    expect(button.y).toBe(99);
    expect(button.height).toBe(32);
    expect(button.width).toBe(137);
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
    expect.soft(action).toEqual({x:16,y:35,width:92,height:32});
  }
});

test('142 · пояснение к правилам доступа видно полностью', async ({page}) => {
  const screen = 'settings:integrations@Singularity~rules';
  for (const width of [1440,390]) {
    await page.setViewportSize({width,height:920});
    await page.goto('/#screen='+encodeURIComponent(screen));
    const text = page.locator('#screen .row .caption').filter({hasText:'не подошло ни одно правило'}).first();
    await text.waitFor({timeout:5000});
    await page.evaluate(()=>document.fonts.ready);
    expect.soft(await text.evaluate(t=>t.scrollHeight-t.clientHeight), 'скрытая высота при ширине '+width).toBe(0);
  }
});

test('Шапка ПК · 28 px на «Здоровье», остальные 20 px, положение подзаголовка сохранено', async ({page}) => {
  await page.setViewportSize({width:1440,height:920});
  for (const [screen,x,y,size='20px'] of [['health',302,12,'28px'],['calendar',302,12],['settings:storages@local',510,40],['settings:integrations@Singularity~rules',510,40]]) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const head=page.locator('#screen[data-screen="'+screen+'"] .header h1');
    await head.waitFor();
    await page.evaluate(()=>document.fonts.ready);
    const props=await head.evaluate(h=>{
      const {x,y,height}=h.getBoundingClientRect();
      return {x,y,height,size:getComputedStyle(h).fontSize};
    });
    expect.soft(props,screen).toEqual({x,y,height:screen==='health'?31:26,size});
    if (screen==='calendar') expect.soft(Math.round((await page.locator('#screen .header .label').boundingBox()).y)).toBe(47);
  }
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
    expect.soft([box.x,box.width],id).toEqual([302,1120]);
    expect.soft((await form.locator('[name=to]').boundingBox()).x,id).toBe(489);
    const body=await form.locator('[name=body]').boundingBox();
    expect.soft([body.x,body.width,Math.round(body.height)],id).toEqual([321,1082,322]);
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
  const names={'120':'Qwen 3','121':'OpenRouter · Qwen 3','141':'Singularity','142':'Singularity','143':'Singularity'};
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
    for (const screen of ['settings','health','calendar','inbox','tasks']) {
      await page.goto('/#screen='+screen);
      await page.locator('#screen[data-screen="'+screen+'"]').waitFor();
      const active = await page.locator('#tabbar .tab').evaluateAll(tabs => tabs
        .filter(t => getComputedStyle(t).backgroundColor !== 'rgba(0, 0, 0, 0)')
        .map(t => t.querySelector('.tab-name').innerText));
      expect.soft(active,screen+' '+width).toEqual([{calendar:'Календарь', inbox:'Почта', tasks:'Задачи'}[screen] || 'Меню']);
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
    const row = page.locator('#screen[data-screen="inbox"] .mail-inbox-row:visible')
      .filter({has:page.locator('.mail-time')}).first();
    await expect(row.locator('.name-line .row-link')).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const layout = await row.evaluate(el => {
      const sender = el.querySelector('.name-line .row-link');
      const clock = el.querySelector('.mail-time');
      sender.textContent = 'ДлинноеИмя'.repeat(30);
      const a = sender.parentElement.getBoundingClientRect();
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
    expect((await row.locator('.avatar').boundingBox()).width).toBe(width<=720?40:32);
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
  const first = screen.locator('.mail-inbox-row:visible').filter({has:page.locator('.row-link')}).first();
  const target = await first.getAttribute('data-goto');
  await first.locator('.row-link').click();
  await expect(screen).toHaveAttribute('data-screen', target);
  const list = page.locator('#mail-list');
  await expect(list).toBeVisible({timeout:3000});
  await expect(list.locator('[aria-current]')).toHaveAttribute('data-mail-target',target);
  await expect(list.locator('.mail-context')).toHaveText('owner@example.org');
  await expect(list.getByRole('link',{name:'Папки'})).toHaveAttribute('data-mail-target','mail-client:folders');
  const next = list.locator('.mail-entry:not([aria-current])').first();
  const nextTarget = await next.getAttribute('data-mail-target',{timeout:3000});
  await next.press('Enter');
  await expect(screen).toHaveAttribute('data-screen',nextTarget);
  await expect(list.locator('[aria-current]')).toHaveAttribute('data-mail-target',nextTarget);
  for (const width of [1440, 1200, 768, 390, 320, 390]) {
    await page.setViewportSize({width,height:844});
    await expect(list).toBeVisible({visible:width >= 1200});
    expect(await screen.evaluate(el => el.scrollWidth <= el.clientWidth &&
      el.getBoundingClientRect().right <= innerWidth)).toBe(true);
    if (width >= 1200) {
      const rail = await list.boundingBox();
      expect(rail.x + rail.width).toBeLessThanOrEqual((await screen.boundingBox()).x);
    }
  }
  await expect(screen).toHaveAttribute('data-screen',nextTarget);
  await page.getByRole('link',{name:'К списку писем'}).click({timeout:3000});
  await expect(screen).toHaveAttribute('data-screen',address);
  await expect(list).toHaveCount(0);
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
    } finally {
      release();
      await page.close();
    }
  }
});

test('П01 · письма видны при входе до разбора спама, без открытия переписки', async ({page}) => {
  const requests = [];
  page.on('request', r => {
    if (new URL(r.url()).searchParams.get('screen')?.startsWith('msg:')) requests.push(r.url());
  });
  const address = 'inbox@owner@example.org';
  await page.setViewportSize({width:1910,height:800});
  await page.goto('/#screen='+encodeURIComponent(address));
  const groups = page.locator('.inbox-groups');
  const preview = page.locator('.inbox-preview');
  const first = groups.locator('.mail-inbox-row').first();
  await expect(first).toBeInViewport();
  await expect(preview).toContainText('Анна Ковалёва');
  await expect(page.locator('.inbox-review')).toContainText('Похоже на спам');
  for (const width of [1910,1440,1200,1199,768,390,320,1440]) {
    await page.setViewportSize({width,height:800});
    await expect(first).toBeInViewport();
    await expect(preview).toBeVisible({visible:width>=1200});
    if (width <= 390) await expect(page.locator('#tabbar .tab.selected .tab-name')).toHaveText('Почта');
    for (const panel of [groups,page.locator('.inbox-review')]) {
      expect(await panel.evaluate(el => el.scrollWidth <= el.clientWidth),String(width)).toBe(true);
    }
    if (width>=1200) {
      const rail=await groups.boundingBox();
      expect(rail.x+rail.width).toBeLessThanOrEqual((await preview.boundingBox()).x);
    }
  }
  const summary=page.locator('.inbox-spam > summary');
  const batch=page.locator('.inbox-spam').getByText('Подтвердить все, кроме отмеченных',{exact:true});
  await expect(batch).toBeHidden();
  await summary.press('Enter');
  await expect(batch).toBeVisible();
  expect(requests).toEqual([]);
  const target=await first.getAttribute('data-goto');
  await preview.getByRole('link',{name:'Открыть письмо'}).click();
  await expect(page.locator('#screen')).toHaveAttribute('data-screen',target);
  await expect(page.locator('#mail-list [aria-current]')).toHaveAttribute('data-mail-target',target);
  await page.locator('#mail-list .mail-return').click();
  await expect(batch).toBeVisible();
});

test.describe('Телефон · сенсорный ввод', () => {
  test.use({hasTouch:true});
  test('Порядок разделов, переходы и уведомления', async ({page}) => {
    for (const width of [320,390,720]) {
      await page.setViewportSize({width,height:844});
      await page.goto('/#screen=inbox');
      await expect(page.locator('#tabbar .tab-name')).toHaveText(['Меню','Почта','Календарь','Задачи','Чаты']);
      const bell=page.locator('.header .phone-bell');
      await expect(bell).toBeVisible();
      await page.locator('#tabbar .tab').filter({hasText:'Календарь'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','calendar');
      await expect(bell).toHaveCSS('width','44px');
      await expect(bell).toHaveCSS('height','44px');
      await bell.press('Enter');
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','notifications');
      await expect(bell).toHaveCount(0);
      await page.locator('#tabbar .tab').filter({hasText:'Задачи'}).tap();
      await expect(page.locator('#screen')).toHaveAttribute('data-screen','tasks');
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
  const groups = page.locator('.inbox-groups');
  const list = page.locator('#mail-list');
  const open = async () => {
    await groups.locator('.mail-inbox-row:visible .row-link').first().click();
    await expect(list).toBeVisible();
  };
  await expect(groups).toBeVisible();
  await divider.press('Home');
  await expect.poll(() => groups.evaluate(el => el.offsetWidth)).toBe(320);
  await divider.press('Enter');
  await open();
  const width = () => list.evaluate(el => el.offsetWidth);
  const initial = await width();
  await divider.press('ArrowRight');
  await expect.poll(width).toBe(initial + 10);
  const box = await divider.boundingBox();
  await page.mouse.move(box.x + 6, box.y + 100);
  await page.mouse.down();
  await page.mouse.move(box.x + 86, box.y + 100, {steps:5});
  await page.mouse.up();
  await expect.poll(width).toBe(initial + 90);
  await page.locator('#mail-list .mail-return').click();
  await open();
  await expect.poll(width).toBe(initial + 90);
  await divider.press('End');
  await page.setViewportSize({width:1200, height:800});
  await expect.poll(() => page.locator('#screen').evaluate(el => el.offsetWidth)).toBeGreaterThanOrEqual(420);
  await divider.press('Enter');
  await page.setViewportSize({width:1440, height:920});
  await expect.poll(width).toBe(initial);
  await page.setViewportSize({width:390, height:844});
  await expect(divider).toBeHidden();
  await expect(list).toBeHidden();
  await expect(page.locator('.mail-compact-return')).toBeVisible();
});
