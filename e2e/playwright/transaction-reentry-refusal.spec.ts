import { expect, test, type Page } from './support/fixtures';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';
import { daysFromTodayISO } from './support/dates';

/**
 * Rekenraam/rekenraam#78: voided and deleted entries do not hold back a close or a disable, so
 * an unvoid or restore can find that an account or category no longer takes
 * the entry's posting on its own date. Both surfaces show the refusal with the
 * record's name and the dated repair, and the entry keeps its state.
 * Phone-sized screen.
 */

test.use({ viewport: { width: 390, height: 844 } });

async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const checking = await createCashAccount(page, csrfToken, `Reentry checking ${suffix}`, currencyID, daysFromTodayISO(-60));
  const fuel = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Reentry fuel ${suffix}`, category_type: 'expense'
  });
  const day = daysFromTodayISO(-10);
  const spend = (description: string) =>
    apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: day, status: 'posted', description,
      journal_entries: [{ entry_date: day, postings: [
        { account_id: checking.id, commodity_id: currencyID, quantity_value: '-1200', quantity_scale: 2 },
        { account_id: fuel.id, commodity_id: currencyID, quantity_value: '1200', quantity_scale: 2 }
      ] }]
    });
  const lifecycle = (id: number, action: string) =>
    apiJSON(page, 'POST', `/api/v1/transactions/${id}/${action}`, csrfToken, { change_reason: 'setup' });
  const read = (id: number) => page.request.get(`/api/v1/transactions/${id}`);
  return { csrfToken, suffix, checking, fuel, spend, lifecycle, read };
}

test('a Deleted restore refused by a disabled category names it and the repair date', async ({ page }) => {
  const s = await seed(page);
  const description = `Reentry deleted ${s.suffix}`;
  const subject = await s.spend(description);
  await s.lifecycle(subject.id, 'soft-delete');
  await apiJSON(page, 'POST', `/api/v1/categories/${s.fuel.id}/disable`, s.csrfToken, { effective_from: daysFromTodayISO(-20) });

  await page.goto('/app/ledger/transactions?view=deleted');
  const row = page.getByRole('row').filter({ hasText: description });
  await row.getByRole('button', { name: /^Restore/ }).click();
  const alert = page.getByRole('alert').filter({ hasText: `The category Reentry fuel ${s.suffix} was disabled before` });
  await expect(alert).toBeVisible();
  await expect(alert).toContainText('Restore it with a change effective');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await s.read(subject.id)).status(), 'the entry stays deleted').toBe(404);
  await expect(row).toBeVisible();
});

test('an unvoid refused by a closed account names it and the repair date', async ({ page }) => {
  const s = await seed(page);
  const subject = await s.spend(`Reentry voided ${s.suffix}`);
  await s.lifecycle(subject.id, 'void');
  await apiJSON(page, 'POST', `/api/v1/accounts/${s.checking.id}/close`, s.csrfToken, { closed_on: daysFromTodayISO(-20) });

  await page.goto(`/app/ledger/transactions?transaction_id=${subject.id}`);
  await page.getByRole('button', { name: 'Unvoid…' }).click();
  const dialog = page.getByRole('dialog', { name: 'Unvoid transaction' });
  await dialog.getByLabel('Reason').fill('charge was real');
  await dialog.getByRole('button', { name: 'Unvoid', exact: true }).click();
  const alert = dialog.getByRole('alert');
  await expect(alert).toContainText(`Reentry checking ${s.suffix} did not accept postings on`);
  await expect(alert).toContainText('Reopen or restore it with a change effective');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const after = await s.read(subject.id);
  expect((await after.json()).status, 'the entry stays voided').toBe('voided');
});
