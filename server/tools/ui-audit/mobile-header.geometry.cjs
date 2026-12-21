'use strict';

const {test, expect} = require('@playwright/test');

// Нужны тестовые письма 5 и 6 и сводка загруженных файлов из seedCapture.
async function openScreen(page, screen) {
  await page.goto('/#screen='+encodeURIComponent(screen));
  const root = page.locator('#screen[data-screen="'+screen+'"]');
  await expect(root.locator('[data-centre-open]')).toBeVisible();
  await root.evaluate(async el => {
    await document.fonts.ready;
    await Promise.all(el.getAnimations().map(animation => animation.finished));
  });
  return root;
}

test('023 и 024 · меню письма остаётся в ряду действий под заголовком', async ({page}) => {
  await page.setViewportSize({width:390,height:844});
  for (const screen of ['msg:6','msg:5']) {
    const root = await openScreen(page, screen);
    const controls = root.locator('.header .controls');
    const first = await controls.locator('.action').first().boundingBox();
    const menu = controls.locator('.row-menu > summary').first();
    const box = await menu.boundingBox();
    expect(box.y).toBeCloseTo(first.y, 0);
    expect(box.x + box.width).toBeLessThanOrEqual(390);
    await menu.click();
    await expect(controls.locator('.row-menu[open]')).toBeVisible();
    await menu.click();
    await expect(controls.locator('.row-menu[open]')).toHaveCount(0);
  }
});

test('049 · поиск файлов и подписи сводки не перекрываются на телефоне', async ({page}) => {
  for (const width of [320,390]) {
    await page.setViewportSize({width,height:844});
    const root = await openScreen(page, 'files');
    const search = root.locator('.filters-bar .search');
    const field = await search.boundingBox();
    const filters = await root.locator('.filters-bar .segments').boundingBox();
    expect(field.width).toBeGreaterThanOrEqual(width - 36);
    expect(filters.y).toBeGreaterThanOrEqual(field.y + field.height);
    const figures = await root.locator('.figures').boundingBox();
    const caption = await root.locator('.figures + :is(.caption, .paragraph)').boundingBox();
    expect(caption.y).toBeGreaterThan(figures.y + figures.height);
    await search.click();
    await expect(search).toBeFocused();
  }
});
