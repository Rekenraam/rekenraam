import type { Page } from '@playwright/test';
import { apiJSON } from './support/api';
import { daysFromTodayISO, todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';
import { expect, test } from './support/owned-book';

/**
 * https://github.com/Rekenraam/rekenraam/issues/321: a page that saves
 * something while an older read is still running must end up showing the state
 * after the save, not that read's late answer.
 */

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

/**
 * Holds the next request of `method` to `path`: the server answers it now, the
 * page gets that answer only after `release()`. Later requests pass.
 */
async function holdNext(page: Page, method: string, path: string) {
  let open!: () => void;
  const opened = new Promise<void>((resolve) => { open = resolve; });
  let markAnswered!: () => void;
  const answered = new Promise<void>((resolve) => { markAnswered = resolve; });
  let markDelivered!: () => void;
  const delivered = new Promise<void>((resolve) => { markDelivered = resolve; });
  let taken = false;
  await page.route((url) => url.pathname === path, async (route) => {
    if (taken || route.request().method() !== method) return route.fallback();
    taken = true;
    const response = await route.fetch();
    markAnswered();
    await opened;
    // The page may have cancelled it by now.
    await route.fulfill({ response }).catch(() => undefined);
    markDelivered();
  });
  return { answered, release: () => { open(); return delivered; } };
}

test('a token created while the list is still loading appears in it', async ({ page }) => {
  await readyForLedger(page);
  const older = await holdNext(page, 'GET', '/api/v1/auth/tokens');
  await page.goto('/app/settings/security');
  await older.answered;
  const panel = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Personal access tokens', exact: true }) }).last();
  await panel.getByLabel('Token name', { exact: true }).fill('Early client');
  await panel.getByLabel('Confirm your password', { exact: true }).fill('test-password');
  await panel.getByRole('button', { name: 'Create token', exact: true }).click();
  await expect(panel.getByLabel('Your new token', { exact: true })).toBeVisible();
  await older.release();

  await expect(panel.getByRole('listitem').filter({ hasText: 'Early client' })).toBeVisible();
});

test('a transaction restored while the ledger list was still loading is back in it', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const day = todayISO();
  const cash = await createCashAccount(page, csrfToken, 'Restore cash', currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Restore food', category_type: 'expense' });
  const spent = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: day, status: 'posted', description: 'Restored lunch',
    journal_entries: [{ entry_date: day, postings: [
      { account_id: cash.id, commodity_id: currencyID, quantity_value: '-1000', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '1000', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'POST', `/api/v1/transactions/${spent.id}/soft-delete`, csrfToken, { change_reason: 'duplicate' });

  const older = await holdNext(page, 'GET', '/api/v1/transactions');
  await page.goto('/app/ledger/transactions');
  await older.answered;
  await page.getByTestId('transactions-view-deleted').click();
  const row = page.getByRole('row').filter({ hasText: 'Restored lunch' });
  await row.getByRole('button', { name: /^Restore/ }).click();
  await expect(row).toHaveCount(0);
  await older.release();

  await page.goBack();
  await expect(row).toBeVisible();
});

test('a reconciliation started while the list was being refreshed is listed on return', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const [earlier, today] = [daysFromTodayISO(-1), todayISO()];
  const account = await createCashAccount(page, csrfToken, 'Two statements', currencyID, earlier);
  await apiJSON(page, 'POST', `/api/v1/accounts/${account.id}/reconciliations/start`, csrfToken, {
    commodity_id: currencyID, source_kind: 'statement', statement_date: earlier,
    statement_balance_value: '0', statement_balance_scale: 2
  });
  await page.goto(`/app/ledger/reconcile?account=${account.id}`);
  const listed = page.getByRole('region', { name: 'Unfinished reconciliations', exact: true }).getByRole('listitem');
  await expect(listed).toHaveCount(1);

  // Discarding a session reads the list again; that read is still running
  // when the next session starts.
  const older = await holdNext(page, 'GET', `/api/v1/accounts/${account.id}/reconciliation`);
  await listed.getByRole('button', { name: 'Discard', exact: true }).click();
  await older.answered;
  await page.getByLabel('Statement closing date', { exact: true }).fill(today);
  await page.getByLabel('Statement ending balance', { exact: true }).fill('10.00');
  await page.getByRole('button', { name: 'Start reconciling', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Clear postings', exact: true })).toBeVisible();
  await older.release();

  await page.getByRole('link', { name: 'Payees', exact: true }).click();
  await expect(page).toHaveURL(/payees/);
  await page.goBack();
  await expect(listed).toHaveCount(1);
  await expect(listed.getByRole('button', { name: 'Resume', exact: true })).toBeVisible();
  await expect(listed).toContainText('10.00');
});

test('a budget target saved while another month opens stays in its own month', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Held budget', category_type: 'expense' });
  await page.goto('/app/planning/budgets?month=2020-01');
  const target = page.getByLabel('Target for Held budget', { exact: true });
  const save = page.locator('form').filter({ has: target }).getByRole('button', { name: 'Save', exact: true });
  await target.fill('24');
  const { commodities } = await apiJSON<{ commodities: { id: number }[] }>(page, 'GET', '/api/v1/budgets/month?period_start=2020-01-01');
  const saved = await holdNext(page, 'PUT', `/api/v1/budgets/targets/${category.id}/${commodities[0].id}`);
  await save.click();
  await saved.answered;
  await page.getByLabel('Month', { exact: true }).fill('2020-02');
  await expect(target).toHaveValue('');
  // What is typed for the new month is not part of the earlier save.
  await target.fill('7');
  await saved.release();
  await expect(save).toBeEnabled();
  await expect(target).toHaveValue('7');
  await page.getByLabel('Month', { exact: true }).fill('2020-01');
  await expect(target).toHaveValue('24');
  await page.getByLabel('Month', { exact: true }).fill('2020-02');
  await expect(target).toHaveValue('');
});

test('a budget account choice reaches a later month that was already open', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Budget cash', currencyID);
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Budget food', category_type: 'expense' });
  const month = page.getByLabel('Month', { exact: true });
  const choice = page.locator('label').filter({ hasText: 'Budget cash' }).getByRole('combobox');
  await page.goto(`/app/planning/budgets?month=${daysFromTodayISO(40).slice(0, 7)}`);
  await expect(choice).toHaveValue('on_budget');
  await month.fill(todayISO().slice(0, 7));
  await expect(choice).toHaveValue('on_budget');
  await choice.selectOption('excluded');
  await expect(choice).toBeEnabled();
  await month.fill(daysFromTodayISO(40).slice(0, 7));
  await expect(choice).toHaveValue('excluded');
});

test('the time zone cannot be saved before the stored one is shown', async ({ page }) => {
  await readyForLedger(page);
  const stored = await holdNext(page, 'GET', '/api/v1/settings/preferences');
  await page.goto('/app/settings');
  await stored.answered;
  const save = page.getByRole('button', { name: 'Save preferences', exact: true });
  await expect(page.getByRole('combobox', { name: 'Time zone', exact: true })).toBeDisabled();
  await expect(save).toBeDisabled();
  await stored.release();
  await expect(save).toBeEnabled();
});

test('a currency added in Settings is offered by the report currency picker at once', async ({ page }) => {
  await readyForLedger(page);
  const older = await holdNext(page, 'GET', '/api/v1/currencies');
  await page.goto('/app/settings');
  await older.answered;
  await page.getByRole('navigation', { name: 'Settings sections', exact: true }).getByRole('link', { name: 'Currencies and FX rates', exact: true }).click();
  await page.getByRole('button', { name: 'Add currency', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Add currency', exact: true });
  await dialog.getByLabel('Search', { exact: true }).fill('JPY');
  await dialog.getByRole('button', { name: /^JPY/ }).click();
  await expect(dialog).toHaveCount(0);
  await older.release();

  await page.getByRole('link', { name: 'Reports', exact: true }).first().click();
  await page.getByRole('link', { name: 'Net worth', exact: true }).first().click();
  const offered = page.getByRole('combobox', { name: 'Reporting currency' }).locator('option');
  await expect(offered.filter({ hasText: 'USD' })).toHaveCount(1);
  await expect(offered.filter({ hasText: 'JPY' })).toHaveCount(1);
});
