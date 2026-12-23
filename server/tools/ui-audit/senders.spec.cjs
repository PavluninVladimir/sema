'use strict';

const {test, expect} = require('@playwright/test');

test('021 и 022 · на узком телефоне поиск отправителей не сжимается рядом с фильтром', async ({page}) => {
  await page.setViewportSize({width:320,height:844});
  for (const screen of ['senders','senders@проба']) {
    await page.goto('/#screen='+encodeURIComponent(screen));
    const root = page.locator('#screen[data-screen="'+screen+'"]');
    const filters = root.locator('.filters-bar');
    const search = filters.locator('.search');
    await expect(search).toBeVisible();
    // On the second route the new screen is visible while still sliding in.
    await root.evaluate(async el => {
      await document.fonts.ready;
      await Promise.all(el.getAnimations().map(animation => animation.finished));
    });
    const box = await search.boundingBox();
    const tabs = await filters.locator('.segments').boundingBox();
    expect(box.x).toBe(18);
    expect(box.width).toBe(284);
    expect(tabs.y).toBeGreaterThanOrEqual(box.y + box.height);
    await search.click();
    await expect(search).toBeFocused();
  }
});
