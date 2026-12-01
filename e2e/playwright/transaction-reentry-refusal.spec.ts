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

const status = async (page: Page, path: string) => (await apiJSON<{ status: string }>(page, 'GET', path)).status;

test('a Deleted restore refused by a disabled category is repaired on its date and retried', async ({ page }) => {
  const s = await seed(page);
  const description = `Reentry deleted ${s.suffix}`;
  const day = daysFromTodayISO(-10);
  const subject = await s.spend(description);
  await s.lifecycle(subject.id, 'soft-delete');
  await apiJSON(page, 'POST', `/api/v1/categories/${s.fuel.id}/disable`, s.csrfToken, { effective_from: daysFromTodayISO(-20) });

  await page.goto('/app/ledger/transactions?view=deleted');
  const row = page.getByRole('row').filter({ hasText: description });
  await row.getByRole('button', { name: /^Restore/ }).click();
  const alert = page.getByRole('alert').filter({ hasText: `The category Reentry fuel ${s.suffix} was disabled before` });
  await expect(alert).toContainText('On the Categories screen, restore it with the effective date');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await s.read(subject.id)).status(), 'the entry stays deleted').toBe(404);

  // The repair the message names, done in the browser on the posting date.
  await page.goto('/app/ledger/categories');
  await page.getByLabel('Status').selectOption('archived');
  await page.getByRole('button', { name: `Restore Reentry fuel ${s.suffix}` }).click();
  const dialog = page.getByRole('dialog', { name: `Restore Reentry fuel ${s.suffix}` });
  await dialog.getByLabel('Effective date (optional)').fill(day);
  await dialog.getByRole('button', { name: 'Restore', exact: true }).click();
  await expect.poll(() => status(page, `/api/v1/categories/${s.fuel.id}`)).toBe('active');

  await page.goto('/app/ledger/transactions?view=deleted');
  await page.getByRole('row').filter({ hasText: description }).getByRole('button', { name: /^Restore/ }).click();
  await expect.poll(async () => (await s.read(subject.id)).status()).toBe(200);
});

test('an unvoid refused by an archived account is repaired by a dated restore and reopen', async ({ page }) => {
  const s = await seed(page);
  const day = daysFromTodayISO(-10);
  const subject = await s.spend(`Reentry voided ${s.suffix}`);
  await s.lifecycle(subject.id, 'void');
  await apiJSON(page, 'POST', `/api/v1/accounts/${s.checking.id}/close`, s.csrfToken, { closed_on: daysFromTodayISO(-20) });
  await apiJSON(page, 'POST', `/api/v1/accounts/${s.checking.id}/archive`, s.csrfToken, { effective_from: daysFromTodayISO(-20) });

  const unvoid = async () => {
    await page.goto(`/app/ledger/transactions?transaction_id=${subject.id}`);
    await page.getByRole('button', { name: 'Unvoid…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Unvoid transaction' });
    await dialog.getByLabel('Reason').fill('charge was real');
    await dialog.getByRole('button', { name: 'Unvoid', exact: true }).click();
    return dialog;
  };
  const alert = (await unvoid()).getByRole('alert');
  await expect(alert).toContainText(`Reentry checking ${s.suffix} was archived on`);
  await expect(alert).toContainText('restore it and then reopen it, both with the effective date');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect((await (await s.read(subject.id)).json()).status, 'the entry stays voided').toBe('voided');

  // Restore and then reopen from the posting date, under Account actions.
  await page.goto(`/app/ledger/accounts/${s.checking.id}/register`);
  const actions = page.getByRole('region', { name: 'Account actions', exact: true });
  await actions.locator('summary').click();
  await actions.getByLabel('Effective date (optional)').fill(day);
  await actions.getByRole('button', { name: `Restore Reentry checking ${s.suffix}` }).click();
  await expect.poll(() => status(page, `/api/v1/accounts/${s.checking.id}`)).toBe('closed');
  // The date stays filled for the second step.
  await expect(actions.getByLabel('Effective date (optional)')).toHaveValue(day);
  await actions.getByRole('button', { name: `Reopen Reentry checking ${s.suffix}` }).click();
  await expect.poll(() => status(page, `/api/v1/accounts/${s.checking.id}`)).toBe('active');

  await unvoid();
  await expect.poll(async () => (await (await s.read(subject.id)).json()).status).toBe('posted');
});
