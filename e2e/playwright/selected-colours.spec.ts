import { expect, test } from './support/fixtures';
import { test as ownedBookTest } from './support/owned-book';
import { expectNoAccessibilityViolations } from './support/a11y';
import { ensureBrowserSession, useDarkTheme } from './support/session';
import { CURRENT_PAGE, expectFinalColoursAtOnce, expectReadableWhileHovered } from './support/selected-colours';

// https://github.com/Rekenraam/rekenraam/issues/320
// The settings links and the rate direction buttons took the hover fill
// while selected, right under the pointer that had just clicked them (1.19:1
// light, 1.48:1 dark), and faded there through unreadable colours. The default
// currency buttons in first-time setup faded the same way.

for (const theme of ['light', 'dark'] as const) {
  test(`selected settings controls stay readable while hovered (${theme})`, async ({ page }) => {
    await ensureBrowserSession(page);
    if (theme === 'dark') await useDarkTheme(page);
    await page.goto('/app/settings/currencies');
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);

    const directions = page.getByRole('group', { name: 'Rate direction' }).getByRole('button');
    await expect(directions).toHaveCount(3);
    for (const index of [2, 1, 0]) {
      await expectReadableWhileHovered(page, directions.nth(index), `${theme} rate direction ${index}`);
    }

    const links = page.getByRole('navigation', { name: 'Settings sections' });
    for (const name of ['Preferences', 'Currencies and FX rates']) {
      await expectReadableWhileHovered(page, links.getByRole('link', { name, exact: true }), `${theme} ${name}`, CURRENT_PAGE);
    }
  });
}

test('selected settings controls have their final colours at once', async ({ page }) => {
  await ensureBrowserSession(page);
  await page.goto('/app/settings/currencies');
  await expectFinalColoursAtOnce(
    page.getByRole('group', { name: 'Rate direction' }).getByRole('button', { pressed: false }).first(), 'rate direction'
  );
  await expectFinalColoursAtOnce(
    page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Preferences', exact: true }), 'Preferences', CURRENT_PAGE
  );
});

// The currency step is shown once per book, so this needs its own.
ownedBookTest('a default currency chosen in first-time setup has its final colours at once', async ({ page }) => {
  await page.goto('/');
  await page.getByLabel('Username').fill('owner');
  await page.getByLabel('Password').fill('test-password');
  await page.getByRole('button', { name: 'Create owner' }).click();
  await expect(page.getByRole('heading', { name: 'Choose default currencies' })).toBeVisible();

  await expectFinalColoursAtOnce(page.getByRole('button', { pressed: false }).filter({ hasText: /^EUR/ }), 'EUR');
  // The currency's name is fainter than its code, and must still be readable on the selected fill.
  await expectNoAccessibilityViolations(page, 'currency setup with a currency chosen');
});
