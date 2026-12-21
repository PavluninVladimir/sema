'use strict';

const {test, expect} = require('@playwright/test');

test('021 и 022 · на узком телефоне поиск отправителей не сжимается рядом с фильтром', async ({page}) => {
  await page.setViewportSize({width:320,height:844});
  for (const screen of ['senders','senders@проба']) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const filters = page.locator('#screen[data-screen="'+screen+'"] .filters-bar');
    const search = filters.locator('.search');
    await expect(search).toBeVisible();
    const box = await search.boundingBox();
    const tabs = await filters.locator('.segments').boundingBox();
    expect(box.x).toBe(18);
    expect(box.width).toBe(284);
    expect(tabs.y).toBeGreaterThanOrEqual(box.y + box.height);
    await search.click();
    await expect(search).toBeFocused();
  }
});
