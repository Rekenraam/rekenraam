import { expect, test } from './support/fixtures';
import { readyForLedger } from './support/ledger';
import { expectReadableWhileHovered } from './support/selected-colours';
import { useDarkTheme } from './support/session';

// #522 / PR #527 review — the selected Due / Templates view must stay readable
// while the pointer is still over it. A shared hover fill once replaced
// bg-selected under text-selected-foreground (1.16:1 light, 1.78:1 dark), and
// class-name assertions passed regardless, so this measures what renders.

for (const theme of ['light', 'dark'] as const) {
  test(`selected recurring view stays readable while hovered (${theme})`, async ({ page }) => {
    await readyForLedger(page);
    await page.goto('/app/planning/recurring');
    if (theme === 'dark') await useDarkTheme(page);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);

    const views = page.getByRole('group', { name: 'Recurring views' });
    for (const name of ['Templates', 'Due for review']) {
      await expectReadableWhileHovered(page, views.getByRole('button', { name, exact: true }), `${theme} ${name}`);
    }
  });
}
