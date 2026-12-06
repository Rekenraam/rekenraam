import { expect, test, type Page } from './support/fixtures';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

// [#19](https://github.com/Rekenraam/rekenraam/issues/19) review of PR 131: the switcher reopens the same route for another
// object, so the page stays mounted. A transaction opened beside the list
// belongs to the object being left: its detail, and the correction and
// reversal actions in it, must close on the switch, never stay open beside
// the next object's list. Desktop only: on a phone the detail is a modal over
// the switcher.

test.use({ viewport: { width: 1280, height: 900 } });

const detail = (page: Page) => page.getByRole('complementary', { name: 'Actions', exact: true });
const combobox = (page: Page) => page.getByRole('combobox', { name: 'Search', exact: true });

// Ten random letters stay apart under fuzzy search (bug class 96).
function word(): string {
  return Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join('');
}

async function openThenSwitch(page: Page, rowText: string, target: string, targetPath: string) {
  await page.getByText(rowText, { exact: true }).first().click();
  await expect(detail(page)).toBeVisible();
  await page.getByRole('heading', { level: 1 }).getByRole('button').click();
  await combobox(page).fill(target);
  await expect(page.getByRole('dialog', { name: 'Search', exact: true }).getByRole('option')).toHaveCount(1);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(url => url.pathname === targetPath);
  await expect(page.getByRole('heading', { level: 1 })).toContainText(target);
  await expect(detail(page)).toHaveCount(0);
}

test('switching accounts closes the transaction opened in the register being left', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = word();
  const from = await createCashAccount(page, csrfToken, `Detail from ${suffix}`, currencyID);
  const to = await createCashAccount(page, csrfToken, `Detail to ${word()}`, currencyID);
  const description = `Detail move ${suffix}`;
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: todayISO(), status: 'posted', description,
    journal_entries: [{ entry_date: todayISO(), postings: [
      { account_id: from.id, quantity_value: '-500', quantity_scale: 2, commodity_id: currencyID },
      { account_id: to.id, quantity_value: '500', quantity_scale: 2, commodity_id: currencyID }
    ] }]
  });
  await page.goto(`/app/ledger/accounts/${from.id}/register`);
  await openThenSwitch(page, description, to.name, `/app/ledger/accounts/${to.id}/register`);
});

test('switching categories closes the transaction opened in the category being left', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = word();
  const cash = await createCashAccount(page, csrfToken, `Detail cash ${suffix}`, currencyID);
  const create = (name: string) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken,
    { name, category_type: 'expense', allows_postings: true });
  const fromName = `Detail spend ${suffix}`;
  const toName = `Detail other ${word()}`;
  const from = await create(fromName);
  const to = await create(toName);
  const description = `Detail purchase ${suffix}`;
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: todayISO(), status: 'posted', description,
    journal_entries: [{ entry_date: todayISO(), postings: [
      { account_id: cash.id, quantity_value: '-700', quantity_scale: 2, commodity_id: currencyID },
      { account_id: from.id, quantity_value: '700', quantity_scale: 2, commodity_id: currencyID }
    ] }]
  });
  await page.goto(`/app/ledger/categories/${from.id}`);
  await openThenSwitch(page, description, toName, `/app/ledger/categories/${to.id}`);
});

test('switching instruments closes the buy opened on the instrument being left', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = word();
  const cash = await createCashAccount(page, csrfToken, `Detail broker cash ${suffix}`, currencyID);
  const create = (name: string, symbol: string) => apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    commodity_code: symbol, instrument_type: 'stock', display_name: name, symbol,
    quote_commodity_id: currencyID, trading_commodity_id: currencyID, quantity_scale: 0, price_scale: 2, effective_from: todayISO()
  });
  const from = await create(`Detail bought ${suffix}`, word().toUpperCase());
  const toName = `Detail other ${word()}`;
  const to = await create(toName, word().toUpperCase());
  const holding = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/holding-accounts', csrfToken, {
    instrument_id: from.id, name: `Detail holding ${suffix}`, opened_on: todayISO(), effective_from: todayISO()
  });
  const memo = `Detail buy ${suffix}`;
  await apiJSON(page, 'POST', '/api/v1/investments/buy', csrfToken, {
    transaction_date: todayISO(), commodity_id: from.commodity_id, holding_account_id: holding.id,
    cash_account_id: cash.id, cash_commodity_id: currencyID, quantity_value: '1', quantity_scale: 0,
    cash_amount_value: '1000', cash_amount_scale: 2, memo
  });
  await page.goto(`/app/investments/instruments/${from.commodity_id}`);
  await openThenSwitch(page, memo, toName, `/app/investments/instruments/${to.commodity_id}`);
});

// PR 131 review round 2: the keyed workspace drops the panel of the object
// being left, so an edit or correction with unsaved changes must ask first,
// as New transaction does, whether history or a link moves to another
// object. An untouched one closes without asking.
for (const [action, heading] of [['Edit', 'Edit transaction'], ['Create correction', 'Create correction']] as const) {
  test(`Back to another register asks before an unsaved ${action === 'Edit' ? 'edit' : 'correction'} is lost`, async ({ page }) => {
    const { csrfToken, currencyID } = await readyForLedger(page);
    const suffix = word();
    const from = await createCashAccount(page, csrfToken, `History from ${suffix}`, currencyID);
    const to = await createCashAccount(page, csrfToken, `History to ${word()}`, currencyID);
    const description = `History move ${suffix}`;
    await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: todayISO(), status: 'posted', description,
      journal_entries: [{ entry_date: todayISO(), postings: [
        { account_id: from.id, quantity_value: '-500', quantity_scale: 2, commodity_id: currencyID },
        { account_id: to.id, quantity_value: '500', quantity_scale: 2, commodity_id: currencyID }
      ] }]
    });
    const fromPath = `/app/ledger/accounts/${from.id}/register`;
    const toPath = `/app/ledger/accounts/${to.id}/register`;
    // Switch in the app, as the owner does: two page.goto calls would be two
    // documents, and Back between them never reaches the app's guard.
    await page.goto(fromPath);
    await page.getByRole('heading', { level: 1 }).getByRole('button').click();
    await combobox(page).fill(to.name);
    await expect(page.getByRole('dialog', { name: 'Search', exact: true }).getByRole('option')).toHaveCount(1);
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(url => url.pathname === toPath);
    const open = async () => {
      await page.getByText(description, { exact: true }).first().click();
      await detail(page).getByRole('button', { name: action, exact: true }).click();
      await expect(detail(page).getByRole('heading', { name: heading, exact: true })).toBeVisible();
    };
    const discard = page.getByRole('alertdialog', { name: 'Discard your changes?', exact: true });

    // Untouched: Back leaves without asking.
    await open();
    await page.evaluate(() => history.back());
    await expect(page).toHaveURL(url => url.pathname === fromPath);
    await expect(detail(page)).toHaveCount(0);
    await page.evaluate(() => history.forward());
    await expect(page).toHaveURL(url => url.pathname === toPath);

    // Changed: Back asks, and Keep editing stays with the change.
    await open();
    const field = detail(page).getByLabel('Description', { exact: true });
    await field.fill(`${description} changed`);
    await page.evaluate(() => history.back());
    await expect(discard).toBeVisible();
    await discard.getByRole('button', { name: 'Keep editing', exact: true }).click();
    await expect(discard).toHaveCount(0);
    await expect(page).toHaveURL(url => url.pathname === toPath);
    await expect(field).toHaveValue(`${description} changed`);

    // Discarding goes where Back was going.
    await page.evaluate(() => history.back());
    await discard.getByRole('button', { name: 'Discard changes', exact: true }).click();
    await expect(page).toHaveURL(url => url.pathname === fromPath);
    await expect(detail(page)).toHaveCount(0);
  });
}

test('Back to another register asks before an unsaved New transaction is lost', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const from = await createCashAccount(page, csrfToken, `Entry from ${word()}`, currencyID);
  const to = await createCashAccount(page, csrfToken, `Entry to ${word()}`, currencyID);
  const fromPath = `/app/ledger/accounts/${from.id}/register`;
  const toPath = `/app/ledger/accounts/${to.id}/register`;
  await page.goto(fromPath);
  await page.getByRole('heading', { level: 1 }).getByRole('button').click();
  await combobox(page).fill(to.name);
  await expect(page.getByRole('dialog', { name: 'Search', exact: true }).getByRole('option')).toHaveCount(1);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(url => url.pathname === toPath);

  await page.getByRole('button', { name: 'New transaction', exact: true }).click();
  const entry = page.getByRole('region', { name: 'New transaction', exact: true });
  await entry.getByLabel('Description', { exact: true }).fill('Unsaved entry');
  await page.evaluate(() => history.back());
  const discard = page.getByRole('alertdialog', { name: 'Discard this transaction?', exact: true });
  await expect(discard).toBeVisible();
  await discard.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(page).toHaveURL(url => url.pathname === toPath);
  await expect(entry.getByLabel('Description', { exact: true })).toHaveValue('Unsaved entry');
  await page.evaluate(() => history.back());
  await discard.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(page).toHaveURL(url => url.pathname === fromPath);
  await expect(detail(page)).toHaveCount(0);
});
