'use strict';

const {test, expect} = require('@playwright/test');

for (const width of [390, 1290]) {
  test(`после выхода из настроек можно продолжить выбор модели · ${width} px`, async ({page}) => {
    await page.setViewportSize({width, height: 844});
    await page.goto('/#screen=settings%3Amodels');
    const screen = page.locator('#screen');
    await expect(screen).toHaveAttribute('data-screen', 'settings:models');
    const launch = width === 390 ? page.locator('#window [data-centre-open]:visible')
      : page.locator('.desk-rail').getByRole('button', {name: 'Пространства и профили', exact: true});
    await expect(launch).toBeVisible();
    await launch.click();
    const dialog = page.getByRole('dialog', {name: 'Настройки', exact: true});
    await expect(dialog).toBeVisible();
    const focused = width === 390 ? dialog.getByRole('searchbox') : dialog.locator('.centre-profile > summary');
    await expect(focused).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(launch).toBeFocused();
    await expect(screen).toHaveAttribute('data-screen', 'settings:models');

    const classifier = screen.getByRole('row').filter({hasText: 'Классификатор писем'});
    await classifier.getByRole('button', {name: 'Настроить классификатор писем', exact: true}).click();
    await expect(screen).toHaveAttribute('data-screen', 'settings:models~classifier');
  });
}
