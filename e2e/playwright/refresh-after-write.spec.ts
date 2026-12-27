import type { Page } from '@playwright/test';
import { apiJSON, ownerToday } from './support/api';
import { daysFromTodayISO, todayISO } from './support/dates';
import { createCashAccount, ensureCurrency, readyForLedger } from './support/ledger';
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

/** Budgets lists this month's spending; opening it first leaves it cached. */
async function budgetsOpenedFirst(page: Page, category: string) {
  await page.goto('/app/planning/budgets');
  const row = page.locator('form').filter({ has: page.getByLabel(`Target for ${category}`, { exact: true }) });
  await expect(row).toBeVisible();
  return row;
}

test('Budgets counts a transaction restored after it was opened', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const cash = await createCashAccount(page, csrfToken, 'Budget restore cash', currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Budget restore food', category_type: 'expense' });
  const day = todayISO();
  const spent = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: day, status: 'posted', description: 'Restored dinner',
    journal_entries: [{ entry_date: day, postings: [
      { account_id: cash.id, commodity_id: currencyID, quantity_value: '-1000', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '1000', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'POST', `/api/v1/transactions/${spent.id}/soft-delete`, csrfToken, { change_reason: 'duplicate' });

  const budget = await budgetsOpenedFirst(page, 'Budget restore food');
  await expect(budget).not.toContainText('10.00');
  await page.getByRole('link', { name: 'Ledger', exact: true }).first().click();
  await page.getByRole('link', { name: 'Transactions', exact: true }).first().click();
  await page.getByTestId('transactions-view-deleted').click();
  const row = page.getByRole('row').filter({ hasText: 'Restored dinner' });
  await row.getByRole('button', { name: /^Restore/ }).click();
  await expect(row).toHaveCount(0);

  await page.getByRole('link', { name: 'Planning', exact: true }).first().click();
  await page.getByRole('link', { name: 'Budgets', exact: true }).first().click();
  await expect(budget).toContainText('10.00');
});

test('Budgets counts a recurring draft posted after it was opened', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const cash = await createCashAccount(page, csrfToken, 'Budget rent cash', currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Budget rent', category_type: 'expense' });
  const template = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/recurring/templates', csrfToken, {
    name: 'Budget rent due', frequency: 'daily', starts_on: await ownerToday(page), lead_days: 0, description: 'Budget rent due',
    postings: [
      { account_id: cash.id, commodity_id: currencyID, quantity_value: '-5000', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '5000', quantity_scale: 2 }
    ]
  });
  await apiJSON(page, 'POST', `/api/v1/recurring/templates/${template.id}/run-now`, csrfToken, {});

  const budget = await budgetsOpenedFirst(page, 'Budget rent');
  await expect(budget).not.toContainText('50.00');
  await page.getByRole('link', { name: /^Recurring/ }).first().click();
  const due = page.getByRole('article', { name: 'Budget rent due', exact: true });
  await due.getByRole('button', { name: 'Post draft', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(due).toHaveCount(0);

  await page.getByRole('link', { name: 'Budgets', exact: true }).first().click();
  await expect(budget).toContainText('50.00');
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

test('a budget save leaves alone what was typed since, for another currency or over the saved amount', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const euroID = await ensureCurrency(page, csrfToken, 'EUR', 'Euro');
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Typed budget', category_type: 'expense' });
  await page.goto(`/app/planning/budgets?month=2020-01&currency_id=${currencyID}`);
  const target = page.getByLabel('Target for Typed budget', { exact: true });
  const save = page.locator('form').filter({ has: target }).getByRole('button', { name: 'Save', exact: true });

  const first = await holdNext(page, 'PUT', `/api/v1/budgets/targets/${category.id}/${currencyID}`);
  await target.fill('24');
  await save.click();
  await first.answered;
  await target.fill('25');
  await first.release();
  await expect(save).toBeEnabled();
  await expect(target).toHaveValue('25');

  const second = await holdNext(page, 'PUT', `/api/v1/budgets/targets/${category.id}/${currencyID}`);
  await save.click();
  await second.answered;
  await page.getByRole('combobox', { name: 'Currency' }).selectOption(String(euroID));
  await expect(target).toHaveValue('');
  await target.fill('7');
  await second.release();
  await expect(save).toBeEnabled();
  await expect(target).toHaveValue('7');
});

test('a budget save that fails after the month changed names what was not saved', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Failed budget', category_type: 'expense' });
  await page.goto(`/app/planning/budgets?month=2020-01&currency_id=${currencyID}`);
  const target = page.getByLabel('Target for Failed budget', { exact: true });
  const save = page.locator('form').filter({ has: target }).getByRole('button', { name: 'Save', exact: true });
  await target.fill('-5');
  await save.click();
  await expect(page.getByRole('alert')).toContainText('Enter a non-negative amount');

  let fail!: () => void;
  const failed = new Promise<void>((resolve) => { fail = resolve; });
  await page.route(`**/api/v1/budgets/targets/${category.id}/${currencyID}`, async (route) => { await failed; await route.abort('failed'); });
  await target.fill('24');
  const sent = page.waitForRequest((request) => request.method() === 'PUT');
  await save.click();
  await sent;
  await page.getByLabel('Month', { exact: true }).fill('2020-02');
  await expect(target).toHaveValue('');
  fail();
  await expect(page.getByRole('alert')).toContainText('Failed budget for 2020-01 USD');
});

test('a budget save that fails while the next month is still loading says so', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Early failure', category_type: 'expense' });
  await page.goto(`/app/planning/budgets?month=2020-01&currency_id=${currencyID}`);
  const target = page.getByLabel('Target for Early failure', { exact: true });
  const save = page.locator('form').filter({ has: target }).getByRole('button', { name: 'Save', exact: true });
  let fail!: () => void;
  const failed = new Promise<void>((resolve) => { fail = resolve; });
  await page.route(`**/api/v1/budgets/targets/${category.id}/${currencyID}`, async (route) => { await failed; await route.abort('failed'); });
  await target.fill('24');
  await save.click();
  const next = await holdNext(page, 'GET', '/api/v1/budgets/month');
  await page.getByLabel('Month', { exact: true }).fill('2020-02');
  await next.answered;
  fail();
  const message = page.getByRole('alert').filter({ hasText: 'Early failure for 2020-01 USD' });
  await expect(message).toBeVisible();
  await next.release();
  await expect(target).toHaveValue('');
  await expect(message).toBeVisible();
  // It goes when the owner opens another month.
  await page.getByLabel('Month', { exact: true }).fill('2020-03');
  await expect(message).toHaveCount(0);
});

test('a budget target stays when Save is pressed without a change and goes when it is emptied', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Kept budget', category_type: 'expense' });
  await page.goto(`/app/planning/budgets?month=2020-01&currency_id=${currencyID}`);
  const target = page.getByLabel('Target for Kept budget', { exact: true });
  const row = page.locator('form').filter({ has: target });
  const save = row.getByRole('button', { name: 'Save', exact: true });
  await target.fill('24');
  await save.click();
  await expect(row).toContainText('$24');
  await expect(save).toBeEnabled();

  const writes: string[] = [];
  page.on('request', (request) => { if (request.method() === 'PUT') writes.push(request.url()); });
  await save.click();
  await target.press('Enter');
  await page.reload();
  await expect(target).toHaveValue(/^24/);
  expect(writes).toEqual([]);

  await target.fill('');
  await save.click();
  await expect(row).not.toContainText('$24');
  await page.reload();
  await expect(target).toHaveValue('');
});

test('changing the month twice before it loads keeps the chosen currency', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  // Listed before USD, so it is what the page falls back to.
  await ensureCurrency(page, csrfToken, 'EUR', 'Euro');
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Steady currency', category_type: 'expense' });
  await page.goto(`/app/planning/budgets?month=2020-01&currency_id=${currencyID}`);
  const currency = page.getByRole('combobox', { name: 'Currency' });
  await expect(currency.locator('option').first()).toHaveText('EUR');
  await expect(currency).toHaveValue(String(currencyID));
  const month = page.getByLabel('Month', { exact: true });
  const february = await holdNext(page, 'GET', '/api/v1/budgets/month');
  await month.fill('2020-02');
  await february.answered;
  await month.fill('2020-03');
  await february.release();
  await expect(page.getByLabel('Target for Steady currency', { exact: true })).toBeVisible();
  await expect(currency).toHaveValue(String(currencyID));
  await expect(page).toHaveURL(new RegExp(`month=2020-03&currency_id=${currencyID}$`));
});

test('a budget account choice that was not saved goes back to the stored one', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Unsaved choice', currencyID);
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Choice food', category_type: 'expense' });
  await page.goto('/app/planning/budgets');
  const choice = page.locator('label').filter({ hasText: 'Unsaved choice' }).getByRole('combobox');
  await page.route(`**/api/v1/budgets/accounts/${account.id}`, (route) => route.abort('failed'));
  await choice.selectOption('excluded');
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(choice).toHaveValue('on_budget');
});

test('a budget target saved while the Planning overview was loading shows there', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Overview budget', category_type: 'expense' });
  await apiJSON(page, 'PUT', `/api/v1/budgets/targets/${category.id}/${currencyID}`, csrfToken, {
    period_start: `${(await ownerToday(page)).slice(0, 7)}-01`, quantity_value: '10000', quantity_scale: 2, change_reason: 'plan'
  });
  const older = await holdNext(page, 'GET', '/api/v1/planning/overview');
  await page.goto('/app/planning');
  await older.answered;
  await page.getByRole('link', { name: 'Budgets', exact: true }).first().click();
  const target = page.getByLabel('Target for Overview budget', { exact: true });
  await expect(target).toHaveValue('100.00');
  await target.fill('250');
  const save = page.locator('form').filter({ has: target }).getByRole('button', { name: 'Save', exact: true });
  await save.click();
  await expect(page.locator('form').filter({ has: target })).toContainText('$250');
  await page.goBack();
  await expect(page).toHaveURL(/\/app\/planning$/);
  await older.release();
  await expect(page.getByTestId('planning-overview')).toContainText('250');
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

test('the time zone cannot be saved while the stored one could not be read', async ({ page }) => {
  await readyForLedger(page);
  let failing = true;
  await page.route('**/api/v1/settings/preferences', (route) => failing && route.request().method() === 'GET'
    ? route.fulfill({ status: 503, contentType: 'application/json', body: '{"error":{"code":"UNAVAILABLE","message":"unavailable"}}' })
    : route.fallback());
  await page.goto('/app/settings');
  const form = page.getByTestId('general-settings');
  const save = form.getByRole('button', { name: 'Save preferences', exact: true });
  const zone = form.getByRole('combobox', { name: 'Time zone', exact: true });
  const again = form.getByRole('button', { name: 'Try again', exact: true });
  await expect(again).toBeVisible();
  await expect(zone).toBeDisabled();
  await expect(zone).toHaveValue('');
  await expect(save).toBeDisabled();
  failing = false;
  await again.click();
  await expect(save).toBeEnabled();
  await expect(again).toHaveCount(0);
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
