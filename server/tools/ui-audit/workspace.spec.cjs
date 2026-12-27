'use strict';

const {test, expect} = require('@playwright/test');

for (const width of [390, 1290]) {
  test(`после выхода из настроек можно продолжить выбор модели · ${width} px`, async ({page}) => {
    await page.setViewportSize({width, height: 844});
    await page.goto('/#screen=settings%3Amodels');
    const screen = page.locator('#screen');
    await expect(screen).toHaveAttribute('data-screen', 'settings:models');
    const launch = page.locator('[data-centre-open]');
    await expect(launch).toHaveCount(1);
    await launch.click();
    const dialog = page.getByRole('dialog', {name: 'Настройки', exact: true});
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('searchbox')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(launch).toBeFocused();
    await expect(screen).toHaveAttribute('data-screen', 'settings:models');

    const classifier = page.locator('tr').filter({hasText: 'Классификатор писем'});
    await classifier.getByRole('button', {name: 'Выбрать модель'}).click();
    await expect(screen).toHaveAttribute('data-screen', 'settings:models~classifier');
  });
}
