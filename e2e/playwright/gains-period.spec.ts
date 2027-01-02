import { expect, test } from './support/fixtures';
import { ownerToday } from './support/api';
import { showGainsFrom } from './support/gains-period';
import { readyForLedger } from './support/ledger';

// The specs that check a record is gone from Gains rely on this (#402): an
// empty page that is still loading would let them pass.
test('choosing the period Gains already shows still waits for its figures', async ({ page }) => {
  await readyForLedger(page);
  const today = await ownerToday(page);
  await page.route('**/api/v1/investments/gains**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 2_000));
    await route.continue();
  });
  await page.goto('/app/investments/gains');
  const loading = page.getByText(/^Loading (gains|period statement)…$/);
  await expect(loading.first()).toBeVisible();

  await showGainsFrom(page, `${today.slice(0, 4)}-01-01`);

  // Read once: a retrying assertion would wait for the figures itself.
  expect(await loading.count()).toBe(0);
});
