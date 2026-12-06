import { expect, test, type Page } from './support/fixtures';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

// PR 131 review round 3 ([#19](https://github.com/Rekenraam/rekenraam/issues/19)): an edit or correction with unsaved changes
// asks before anything replaces it, as New transaction does (#508): the
// New transaction button, another row's Edit after a discard, and Back after
// a change to the transaction type, the direction or the payee link alone.
// Desktop: the editor sits beside the list.

test.use({ viewport: { width: 1280, height: 900 } });

const panel = (page: Page) => page.getByRole('complementary', { name: 'Actions', exact: true });
const discard = (page: Page) => page.getByRole('alertdialog', { name: 'Discard your changes?', exact: true });

// Ten random letters stay apart under fuzzy search (bug class 96).
function word(): string {
  return Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join('');
}

// Two posted expenses, reached by in-app navigation so Back stays inside the
// app: two page.goto calls would be two documents (bug class 98).
async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = word();
  const cash = await createCashAccount(page, csrfToken, `Discard cash ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken,
    { name: `Discard spend ${suffix}`, category_type: 'expense', allows_postings: true });
  const payeeName = `Discard payee ${suffix}`;
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: payeeName });
  const post = (description: string, payeeID?: number) => apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: todayISO(), status: 'posted', description, ...(payeeID ? { payee_id: payeeID } : {}),
    journal_entries: [{ entry_date: todayISO(), postings: [
      { account_id: cash.id, quantity_value: '-900', quantity_scale: 2, commodity_id: currencyID },
      { account_id: category.id, quantity_value: '900', quantity_scale: 2, commodity_id: currencyID }
    ] }]
  });
  const first = `Discard first ${suffix}`;
  const second = `Discard second ${suffix}`;
  // A payee's name titles its row, so the payee gets a row of its own.
  const paid = `Discard paid ${suffix}`;
  await post(first);
  await post(second);
  await post(paid, payee.id);
  await page.goto('/app/ledger');
  // The tab's name carries a review count when the worker's book has one.
  await page.getByRole('navigation', { name: 'Ledger pages', exact: true }).getByRole('link', { name: /^Transactions\b/ }).click();
  await expect(page).toHaveURL(url => url.pathname === '/app/ledger/transactions');
  return { first, second, paid, payeeName };
}

async function edit(page: Page, description: string, row = description) {
  await page.getByRole('row').filter({ hasText: row }).getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(panel(page).getByRole('heading', { name: 'Edit transaction', exact: true })).toBeVisible();
  await expect(panel(page).getByLabel('Description', { exact: true })).toHaveValue(description);
}

async function expectBackAsks(page: Page) {
  await page.evaluate(() => history.back());
  await expect(discard(page)).toBeVisible();
  await discard(page).getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(page).toHaveURL(url => url.pathname === '/app/ledger/transactions');
  await expect(panel(page).getByRole('heading', { name: 'Edit transaction', exact: true })).toBeVisible();
}

test('New transaction asks before it replaces an edit with unsaved changes', async ({ page }) => {
  const { first } = await seed(page);
  await edit(page, first);
  await panel(page).getByLabel('Description', { exact: true }).fill(`${first} changed`);
  const newTransaction = page.getByRole('main').getByRole('button', { name: 'New transaction', exact: true }).first();
  await newTransaction.click();
  await expect(discard(page)).toBeVisible();
  await discard(page).getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(panel(page).getByLabel('Description', { exact: true })).toHaveValue(`${first} changed`);

  await newTransaction.click();
  await discard(page).getByRole('button', { name: 'Discard changes', exact: true }).click();
  await expect(page.getByRole('region', { name: 'New transaction', exact: true })).toBeVisible();
});

test('the next edit is guarded after the previous one was discarded', async ({ page }) => {
  const { first, second } = await seed(page);
  await edit(page, first);
  await panel(page).getByLabel('Description', { exact: true }).fill(`${first} changed`);
  await page.getByRole('row').filter({ hasText: second }).getByRole('button', { name: 'Edit', exact: true }).click();
  await discard(page).getByRole('button', { name: 'Discard changes', exact: true }).click();
  await expect(panel(page).getByLabel('Description', { exact: true })).toHaveValue(second);

  await panel(page).getByLabel('Description', { exact: true }).fill(`${second} changed`);
  await expectBackAsks(page);
  await expect(panel(page).getByLabel('Description', { exact: true })).toHaveValue(`${second} changed`);
});

test('a change to the transaction type alone asks before Back loses it', async ({ page }) => {
  const { first } = await seed(page);
  await edit(page, first);
  await panel(page).getByText('Advanced', { exact: true }).click();
  await panel(page).getByRole('combobox', { name: 'Transaction type', exact: true }).selectOption('adjustment');
  await expectBackAsks(page);
  await expect(panel(page).getByRole('combobox', { name: 'Transaction type', exact: true })).toHaveValue('adjustment');
});

test('a change to the direction alone asks before Back loses it', async ({ page }) => {
  const { first } = await seed(page);
  await edit(page, first);
  const direction = panel(page).getByRole('group', { name: 'Type', exact: true }).getByRole('radio');
  await expect(direction).toHaveCount(2);
  await expect(direction.nth(0)).toBeChecked();
  await direction.nth(1).check();
  await expectBackAsks(page);
  await expect(direction.nth(1)).toBeChecked();
});

test('unlinking the payee alone asks before Back loses it', async ({ page }) => {
  const { paid, payeeName } = await seed(page);
  await edit(page, paid, payeeName);
  await panel(page).getByRole('button', { name: 'Unlink payee', exact: true }).click();
  await expect(panel(page).getByText('Saves as text, not linked to a payee.', { exact: true })).toBeVisible();
  await expectBackAsks(page);
  await expect(panel(page).getByText('Saves as text, not linked to a payee.', { exact: true })).toBeVisible();
});
