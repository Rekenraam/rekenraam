import { readFileSync } from 'node:fs';
import { expect, test, type Page } from './support/fixtures';
import { apiJSON } from './support/api';
import { createCashAccount, expectSavedTransaction, readyForLedger } from './support/ledger';
import { daysFromTodayISO, todayISO } from './support/dates';
import { openInvestmentActivity } from './support/investment-entry';

// #660: a create whose response is lost must not be recorded twice when the
// owner clicks Save again. The form sends one Idempotency-Key with every retry
// of one entry; the server answers the repeat with the stored result. Each
// case lets the first POST reach the server, drops its response, saves again
// and counts the records through the API.

const networkError = 'The server could not be reached. Check the connection and try again.';
const englishMessages = JSON.parse(readFileSync(new URL('../../frontend/messages/settings/en.json', import.meta.url), 'utf8')) as Record<string, string>;
const busyError = englishMessages.api_error_resource_busy;
const resultUnavailableError = englishMessages.api_error_idempotency_key_result_unavailable;

/**
 * Forwards every POST to path and drops the first successful response after
 * the server committed it. Earlier refusals (a reconciliation guard asking
 * for confirmation) reach the page; `answered` lists the committed ones on.
 */
async function loseFirstResponse(page: Page, path: string) {
  const answered: Array<{ status: number; replayed: string | undefined; key: string | null }> = [];
  await page.route(`**${path}`, async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const key = await route.request().headerValue('Idempotency-Key');
    const response = await route.fetch();
    if (answered.length === 0 && !response.ok()) return route.fulfill({ response });
    answered.push({ status: response.status(), replayed: response.headers()['idempotent-replayed'], key });
    if (answered.length === 1) return route.abort('failed');
    return route.fulfill({ response });
  });
  return answered;
}

async function transactionCount(page: Page, accountID: number): Promise<number> {
  const body = await apiJSON<{ transactions: unknown[] }>(page, 'GET', `/api/v1/transactions?account_id=${accountID}&limit=200`);
  return body.transactions.length;
}

test('a transaction saved again after its response was lost is recorded once; a second entry is a second record', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const account = await createCashAccount(page, csrfToken, `Lost response ${suffix}`, currencyID);
  const description = `Lost response coffee ${suffix}`;
  const answered = await loseFirstResponse(page, '/api/v1/transactions');

  const enter = async () => {
    await page.getByRole('button', { name: 'New transaction', exact: true }).click();
    const form = page.getByRole('region', { name: 'New transaction', exact: true });
    await form.getByLabel('Date', { exact: true }).fill(todayISO());
    await form.getByLabel('Description').fill(description);
    await form.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account.name });
    await form.getByLabel('Amount').fill('4.50');
    await form.getByPlaceholder('Search categories').click();
    await form.locator('ul[role="listbox"] button[role="option"]').first().click();
    return form;
  };

  await page.goto('/app/ledger/transactions');
  const form = await enter();
  await form.getByRole('button', { name: 'Save transaction', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();
  await form.getByRole('button', { name: 'Save transaction', exact: true }).click();
  await expectSavedTransaction(page, description);

  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(answered[0].key).toBeTruthy();
  expect(answered[1].key).toBe(answered[0].key);
  expect(await transactionCount(page, account.id)).toBe(1);

  // The same coffee again, entered deliberately: a new entry, a new key.
  await page.unrouteAll({ behavior: 'wait' });
  await page.goto('/app/ledger/transactions');
  const again = await enter();
  const second = page.waitForResponse((response) => response.request().method() === 'POST' && new URL(response.url()).pathname === '/api/v1/transactions');
  await again.getByRole('button', { name: 'Save transaction', exact: true }).click();
  const response = await second;
  expect(response.status()).toBe(201);
  expect(await response.request().headerValue('Idempotency-Key')).not.toBe(answered[0].key);
  await expect.poll(() => transactionCount(page, account.id)).toBe(2);
});

async function investmentSetup(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const date = daysFromTodayISO(-10);
  const instrument = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    commodity_code: `LR${suffix}`, instrument_type: 'stock', display_name: `Lost response shares ${suffix}`,
    quantity_scale: 0, price_scale: 2, quote_commodity_id: currencyID, effective_from: date
  });
  const holding = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/holding-accounts', csrfToken, {
    instrument_id: instrument.id, name: `Lost response holding ${suffix}`, opened_on: date, effective_from: date
  });
  const account = (name: string, accountClass: string, kind: string) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `${name} ${suffix}`, account_class: accountClass, account_kind: kind, default_commodity_id: currencyID,
    allows_postings: true, opened_on: date, effective_from: date
  });
  const cash = await account('Lost response cash', 'asset', 'brokerage_cash');
  const income = await account('Lost response income', 'income', 'income');
  return { instrument: `Lost response shares ${suffix}`, holding, cash, income };
}

test('a buy, a sell and a dividend saved again after a lost response are each recorded once', async ({ page }) => {
  const s = await investmentSetup(page);
  const tradeDate = daysFromTodayISO(-2);
  const lots = async () => (await apiJSON<{ lots: unknown[] }>(page, 'GET', `/api/v1/investments/lots?account_id=${s.holding.id}`)).lots.length;

  await page.goto('/app/investments');

  // Buy.
  let answered = await loseFirstResponse(page, '/api/v1/investments/buy');
  await openInvestmentActivity(page, 'Buy');
  let form = page.locator('form').filter({ has: page.locator('#buy-quantity') });
  await form.locator('#buy-date').fill(tradeDate);
  await form.locator('#buy-instrument').fill(s.instrument);
  await page.getByRole('option').filter({ hasText: s.instrument }).click();
  await form.locator('#buy-holding-account').selectOption(String(s.holding.id));
  await form.locator('#buy-quantity').fill('4');
  await form.locator('#buy-cash-account').selectOption(String(s.cash.id));
  await form.locator('#buy-unit-price').fill('10');
  await form.getByRole('button', { name: 'Record buy', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();
  // Review of PR #669: close Buy and open it again inside the same entry.
  // The working copy comes back, and with it the key and the lost save.
  await form.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.locator('#buy-quantity')).toBeHidden();
  await openInvestmentActivity(page, 'Buy');
  form = page.locator('form').filter({ has: page.locator('#buy-quantity') });
  await expect(form.locator('#buy-quantity')).toHaveValue('4');
  await form.getByRole('button', { name: 'Record buy', exact: true }).click();
  await expect(page.locator('#buy-quantity')).toBeHidden();
  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(answered[1].key).toBe(answered[0].key);
  expect(await transactionCount(page, s.cash.id)).toBe(1);
  expect(await lots()).toBe(1);
  await page.unrouteAll({ behavior: 'wait' });

  // Sell every unit: writing it again would be refused for want of lots, so
  // only the stored result can answer the second save.
  answered = await loseFirstResponse(page, '/api/v1/investments/sell');
  await openInvestmentActivity(page, 'Sell');
  form = page.locator('form').filter({ has: page.locator('#sell-quantity') });
  await form.locator('#sell-date').fill(daysFromTodayISO(-1));
  await form.locator('#sell-instrument').fill(s.instrument);
  await page.getByRole('option').filter({ hasText: s.instrument }).click();
  await form.locator('#sell-holding-account').selectOption(String(s.holding.id));
  await form.locator('#sell-quantity').fill('4');
  await form.locator('#sell-cash-account').selectOption(String(s.cash.id));
  await form.locator('#sell-unit-price').fill('12');
  const confirm = form.getByRole('button', { name: 'Confirm sell', exact: true });
  await expect(confirm).toBeEnabled();
  await confirm.click();
  await expect(form.getByText(networkError)).toBeVisible();
  await expect(confirm).toBeEnabled();
  await confirm.click();
  await expect(page.locator('#sell-quantity')).toBeHidden();
  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(await transactionCount(page, s.cash.id)).toBe(2);
  await page.unrouteAll({ behavior: 'wait' });

  // Cash dividend.
  answered = await loseFirstResponse(page, '/api/v1/investments/dividend');
  await openInvestmentActivity(page, 'dividend');
  form = page.locator('form').filter({ has: page.locator('#div-amount') });
  await form.locator('#div-date').fill(tradeDate);
  await form.locator('#div-cash-account').selectOption(String(s.cash.id));
  await form.locator('#div-income-account').selectOption(String(s.income.id));
  await form.locator('#div-amount').fill('3.25');
  const record = form.getByRole('button', { name: 'Record dividend', exact: true });
  await record.click();
  await expect(form.getByText(networkError)).toBeVisible();
  await record.click();
  await expect(page.locator('#div-amount')).toBeHidden();
  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(await transactionCount(page, s.cash.id)).toBe(3);
});

/** A cash account with one posting reconciled through a statement three days ago. */
async function reconciledAccount(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const opened = daysFromTodayISO(-20);
  const account = await createCashAccount(page, csrfToken, `Confirmed lost ${suffix}`, currencyID, opened);
  const income = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Confirmed lost income ${suffix}`, account_class: 'income', account_kind: 'income', default_commodity_id: currencyID,
    allows_postings: true, opened_on: opened, effective_from: opened
  });
  const seeded = daysFromTodayISO(-10);
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: seeded, status: 'posted',
    journal_entries: [{ entry_date: seeded, postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '10000', quantity_scale: 2 },
      { account_id: income.id, commodity_id: currencyID, quantity_value: '-10000', quantity_scale: 2 }
    ] }]
  });
  const session = await apiJSON<{ id: number; candidates: Array<{ posting_id: number }> }>(page, 'POST', `/api/v1/accounts/${account.id}/reconciliations/start`, csrfToken, {
    commodity_id: currencyID, source_kind: 'statement', statement_date: daysFromTodayISO(-3), statement_balance_value: '10000', statement_balance_scale: 2
  });
  await apiJSON(page, 'PATCH', `/api/v1/reconciliations/${session.id}`, csrfToken, { posting_version_ids: session.candidates.map((candidate) => candidate.posting_id) });
  await apiJSON(page, 'POST', `/api/v1/reconciliations/${session.id}/finish`, csrfToken, { change_reason: 'statement verified' });
  return { account, income, suffix };
}

// Review of PR #669: the save after a confirmed override rebuilt its body
// without the confirmed checkpoints, was refused as another request, and the
// next Save posted the transaction twice.
test('a transaction confirmed over a reconciled period and saved again after a lost response is recorded once', async ({ page }) => {
  const { account, suffix } = await reconciledAccount(page);
  const description = `Confirmed lost ${suffix}`;
  const answered = await loseFirstResponse(page, '/api/v1/transactions');

  await page.goto('/app/ledger/transactions');
  await page.getByRole('button', { name: 'New transaction', exact: true }).click();
  const form = page.getByRole('region', { name: 'New transaction', exact: true });
  await form.getByLabel('Date', { exact: true }).fill(daysFromTodayISO(-5));
  await form.getByLabel('Description').fill(description);
  await form.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account.name });
  await form.getByLabel('Amount').fill('4.50');
  await form.getByPlaceholder('Search categories').click();
  await form.locator('ul[role="listbox"] button[role="option"]').first().click();
  await form.getByRole('button', { name: 'Save transaction', exact: true }).click();
  const warning = page.getByRole('alertdialog', { name: 'This change affects a reconciled period' });
  await warning.getByRole('button', { name: 'Proceed and invalidate', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();
  await form.getByRole('button', { name: 'Save transaction', exact: true }).click();
  await expectSavedTransaction(page, description);

  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(await transactionCount(page, account.id)).toBe(2);
  // A third Save cannot post it again either: the entry is saved and closed.
  await expect(form.getByRole('button', { name: 'Save transaction', exact: true })).toHaveCount(0);
});

// Review of PR #669, round 2: an edited save that also failed replaced the
// confirmed save the key could replay, so restoring the entry was refused as
// another request.
test('a confirmed transaction stays replayable after an edited retry fails too', async ({ page }) => {
  const { account, suffix } = await reconciledAccount(page);
  const description = `Confirmed edited ${suffix}`;
  const answered: Array<{ status: number; replayed: string | undefined; amount: string }> = [];
  let committed = 0;
  await page.route('**/api/v1/transactions', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const amount = JSON.stringify(route.request().postDataJSON()?.journal_entries ?? '');
    if (committed === 1 && answered.length === 1) {
      // The edited save meets a busy server: nothing is written.
      answered.push({ status: 503, replayed: undefined, amount });
      return route.fulfill({ status: 503, contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'RESOURCE_BUSY', message: 'database is busy; retry the request' } }) });
    }
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({ response });
    committed += 1;
    answered.push({ status: response.status(), replayed: response.headers()['idempotent-replayed'], amount });
    if (committed === 1) return route.abort('failed');
    return route.fulfill({ response });
  });

  await page.goto('/app/ledger/transactions');
  await page.getByRole('button', { name: 'New transaction', exact: true }).click();
  const form = page.getByRole('region', { name: 'New transaction', exact: true });
  await form.getByLabel('Date', { exact: true }).fill(daysFromTodayISO(-5));
  await form.getByLabel('Description').fill(description);
  await form.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account.name });
  await form.getByLabel('Amount').fill('4.50');
  await form.getByPlaceholder('Search categories').click();
  await form.locator('ul[role="listbox"] button[role="option"]').first().click();
  const save = form.getByRole('button', { name: 'Save transaction', exact: true });
  await save.click();
  await page.getByRole('alertdialog', { name: 'This change affects a reconciled period' })
    .getByRole('button', { name: 'Proceed and invalidate', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();

  await form.getByLabel('Amount').fill('5.00');
  await save.click();
  await expect(form.getByText(busyError)).toBeVisible();
  await form.getByLabel('Amount').fill('4.50');
  await save.click();
  await expectSavedTransaction(page, description);

  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [503, undefined], [201, 'true']]);
  expect(answered[2].amount).toBe(answered[0].amount);
  expect(await transactionCount(page, account.id)).toBe(2);
});

// Review of PR #669, round 3: the write committed, and the retry arrived
// before the server stored its result. The 409 dropped the confirmed save, so
// the next Save rebuilt the body without the checkpoints and was refused as
// another request; the saved transaction was never shown.
test('a confirmed transaction whose result is not stored yet replays once it is', async ({ page }) => {
  const { account, suffix } = await reconciledAccount(page);
  const description = `Confirmed pending ${suffix}`;
  const answered: Array<{ status: number; replayed: string | undefined; body: string; key: string | null }> = [];
  let committed = 0;
  await page.route('**/api/v1/transactions', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const body = route.request().postData() ?? '';
    const key = await route.request().headerValue('Idempotency-Key');
    if (committed === 1 && answered.length === 1) {
      // The retry arrives while the committing request has not stored its
      // response yet: the server answers without writing.
      answered.push({ status: 409, replayed: undefined, body, key });
      return route.fulfill({ status: 409, contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE', message: 'a request with this Idempotency-Key was already recorded, but its result is not available' } }) });
    }
    const response = await route.fetch();
    if (!response.ok()) return route.fulfill({ response });
    committed += 1;
    answered.push({ status: response.status(), replayed: response.headers()['idempotent-replayed'], body, key });
    if (committed === 1) return route.abort('failed');
    return route.fulfill({ response });
  });

  await page.goto('/app/ledger/transactions');
  await page.getByRole('button', { name: 'New transaction', exact: true }).click();
  const form = page.getByRole('region', { name: 'New transaction', exact: true });
  await form.getByLabel('Date', { exact: true }).fill(daysFromTodayISO(-5));
  await form.getByLabel('Description').fill(description);
  await form.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account.name });
  await form.getByLabel('Amount').fill('4.50');
  await form.getByPlaceholder('Search categories').click();
  await form.locator('ul[role="listbox"] button[role="option"]').first().click();
  const save = form.getByRole('button', { name: 'Save transaction', exact: true });
  await save.click();
  await page.getByRole('alertdialog', { name: 'This change affects a reconciled period' })
    .getByRole('button', { name: 'Proceed and invalidate', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();

  await save.click();
  await expect(form.getByText(resultUnavailableError)).toBeVisible();
  await save.click();
  await expectSavedTransaction(page, description);

  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [409, undefined], [201, 'true']]);
  expect(answered[0].body).toContain('reconciliation_override_checkpoint_ids');
  expect(answered.map((answer) => answer.body)).toEqual([answered[0].body, answered[0].body, answered[0].body]);
  expect(new Set(answered.map((answer) => answer.key)).size).toBe(1);
  expect(await transactionCount(page, account.id)).toBe(2);
});

test('a dividend confirmed over a reconciled period and saved again after a lost response is recorded once', async ({ page }) => {
  const { account, income } = await reconciledAccount(page);
  const answered = await loseFirstResponse(page, '/api/v1/investments/dividend');

  await page.goto('/app/investments');
  await openInvestmentActivity(page, 'dividend');
  const form = page.locator('form').filter({ has: page.locator('#div-amount') });
  await form.locator('#div-date').fill(daysFromTodayISO(-5));
  await form.locator('#div-cash-account').selectOption(String(account.id));
  await form.locator('#div-income-account').selectOption(String(income.id));
  await form.locator('#div-amount').fill('3.25');
  const record = form.getByRole('button', { name: 'Record dividend', exact: true });
  await record.click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Proceed and invalidate', exact: true }).click();
  await expect(form.getByText(networkError)).toBeVisible();
  await record.click();
  await expect(page.locator('#div-amount')).toBeHidden();

  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(await transactionCount(page, account.id)).toBe(2);
});

// #84: a preview-first form reopened after a lost response demanded a new
// preview, which refused what the lost save had already moved.
const unresolvedNotice = englishMessages.investments_save_unresolved;

/** A holding of four units bought ten days ago, and a second empty holding. */
async function heldShares(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const opened = daysFromTodayISO(-20);
  const instrument = async (label: string) => {
    const name = `${label} ${suffix}`;
    const created = await apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
      commodity_code: `${label.slice(0, 2).toUpperCase()}${suffix}`, instrument_type: 'stock', display_name: name,
      quantity_scale: 0, price_scale: 2, quote_commodity_id: currencyID, effective_from: opened
    });
    return { ...created, name };
  };
  // Holding and cash share a brokerage, so the cash account is only suggested.
  const broker = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Lost broker ${suffix}`, account_class: 'asset', account_kind: 'brokerage', default_commodity_id: currencyID,
    allows_postings: false, opened_on: opened, effective_from: opened
  });
  const holding = (instrumentID: number, name: string) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/holding-accounts', csrfToken, {
    instrument_id: instrumentID, name: `${name} ${suffix}`, parent_account_id: broker.id, opened_on: opened, effective_from: opened
  });
  const old = await instrument('Held lost');
  const successor = await instrument('New lost');
  const source = await holding(old.id, 'Lost source');
  const destination = await holding(old.id, 'Lost destination');
  const received = await holding(successor.id, 'Lost successor');
  const cash = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Lost shares cash ${suffix}`, account_class: 'asset', account_kind: 'brokerage_cash', parent_account_id: broker.id, default_commodity_id: currencyID,
    allows_postings: true, opened_on: opened, effective_from: opened
  });
  await apiJSON(page, 'POST', '/api/v1/investments/buy', csrfToken, {
    transaction_date: daysFromTodayISO(-10), commodity_id: old.commodity_id, holding_account_id: source.id, cash_account_id: cash.id,
    quantity_value: '4', quantity_scale: 0, cash_amount_value: '4000', cash_amount_scale: 2, cash_commodity_id: currencyID, cost_basis_method: 'fifo'
  });
  // Every transaction one of these operations could write, per account.
  const recorded = async () => Promise.all([source, destination, received, cash].map((account) => transactionCount(page, account.id)));
  return { old, successor, cash, source, destination, recorded, positionKey: `${source.id}:${old.commodity_id}:${currencyID}`, holdingKey: `${source.id}:${old.commodity_id}` };
}

type HeldShares = Awaited<ReturnType<typeof heldShares>>;

/** Every preview-first activity; those that move every unit refuse their own re-preview. */
const previewFirst: Array<{
  activity: string; path: string; date: string; preview: string; record: string;
  fill(page: Page, s: HeldShares): Promise<void>;
}> = [
  {
    activity: 'external-transfer-out', path: '/api/v1/investments/transfers/external/out', date: '#external-transfer-out-date',
    preview: englishMessages.investments_transfer_internal_preview, record: englishMessages.investments_transfer_submit,
    async fill(page, s) {
      await page.locator('#external-transfer-out-source').selectOption(s.positionKey);
      await page.locator('[id^="external-transfer-out-lot-"]').fill('4');
    }
  },
  {
    activity: 'internal-transfer', path: '/api/v1/investments/transfers/internal', date: '#internal-transfer-date',
    preview: englishMessages.investments_transfer_internal_preview, record: englishMessages.investments_transfer_submit,
    async fill(page, s) {
      await page.locator('#internal-transfer-source').selectOption(s.positionKey);
      await page.locator('#internal-transfer-destination').selectOption(String(s.destination.id));
      await page.locator('[id^="internal-transfer-lot-"]').fill('4');
    }
  },
  {
    activity: 'write-off', path: '/api/v1/investments/write-off', date: '#write-off-date',
    preview: englishMessages.investments_write_off_preview, record: englishMessages.investments_record_write_off,
    async fill(page, s) {
      await page.locator('#write-off-holding').selectOption(s.positionKey);
      await page.locator('#write-off-quantity').fill('4');
      await page.locator('#write-off-reason').fill('issuer liquidated');
    }
  },
  {
    activity: 'share-exchange', path: '/api/v1/investments/share-exchanges', date: '#exchange-date',
    preview: englishMessages.investments_exchange_preview, record: englishMessages.investments_exchange_submit,
    async fill(page, s) {
      await page.getByLabel('Holding to exchange').selectOption(s.holdingKey);
      await page.getByLabel('New instrument').selectOption({ label: s.successor.name });
      await page.getByLabel('New units received').fill('1');
      await page.getByLabel('For old units').fill('1');
    }
  },
  {
    activity: 'cash-and-stock-merger', path: '/api/v1/investments/cash-and-stock-mergers', date: '#merger-date',
    preview: englishMessages.investments_merger_preview, record: englishMessages.investments_merger_submit,
    async fill(page, s) {
      await page.locator('#merger-payable').fill(daysFromTodayISO(-1));
      await page.locator('#merger-holding').selectOption(s.holdingKey);
      await page.locator('#merger-new-instrument').selectOption({ label: s.successor.name });
      await page.locator('#merger-new-units').fill('1');
      await page.locator('#merger-old-units').fill('1');
      await page.locator('#merger-cash').fill('8.00');
      await page.locator('#merger-percent').fill('25');
      await expect(page.locator('#merger-cash-account')).toHaveValue(String(s.cash.id));
    }
  },
  {
    activity: 'spin-off', path: '/api/v1/investments/spin-offs', date: '#spin-off-date',
    preview: englishMessages.investments_spin_off_preview, record: englishMessages.investments_spin_off_submit,
    async fill(page, s) {
      await page.locator('#spin-off-holding').selectOption(s.holdingKey);
      await page.locator('#spin-off-new-instrument').selectOption({ label: s.successor.name });
      await page.locator('#spin-off-new-units').fill('1');
      await page.locator('#spin-off-parent-units').fill('1');
      await page.locator('#spin-off-percent').fill('25');
    }
  },
  {
    activity: 'split', path: '/api/v1/investments/splits', date: '#split-date',
    preview: englishMessages.investments_split_preview, record: englishMessages.investments_split_submit,
    async fill(page, s) {
      await page.locator('#split-holding').selectOption(s.holdingKey);
      await page.locator('#split-new-units').fill('2');
      await page.locator('#split-old-units').fill('1');
    }
  },
  {
    activity: 'capital-return', path: '/api/v1/investments/return-of-capital', date: '#capital-return-effective',
    preview: englishMessages.investments_capital_return_preview, record: englishMessages.investments_capital_return_submit,
    async fill(page, s) {
      await page.locator('#capital-return-position').selectOption(s.positionKey);
      await page.locator('#capital-return-payment').fill(daysFromTodayISO(-1));
      await page.locator('#capital-return-amount').fill('8.00');
      await expect(page.locator('#capital-return-cash')).toHaveValue(String(s.cash.id));
    }
  }
];

for (const form of previewFirst) {
  test(`a lost ${form.activity} is replayed after the activity is reopened, without a new preview`, async ({ page }) => {
    const s = await heldShares(page);
    const before = await s.recorded();
    const answered = await loseFirstResponse(page, form.path);
    const dialog = page.locator('form').filter({ has: page.locator(form.date) });
    const record = dialog.getByRole('button', { name: form.record, exact: true });
    const preview = dialog.getByRole('button', { name: form.preview, exact: true });

    await page.goto('/app/investments');
    await openInvestmentActivity(page, form.activity);
    await page.locator(form.date).fill(daysFromTodayISO(-2));
    await form.fill(page, s);
    await preview.click();
    await record.click();
    await expect(dialog.getByText(networkError)).toBeVisible();
    // Recorded once already; the page does not know it.
    const recorded = await s.recorded();
    expect(recorded).not.toEqual(before);

    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.locator(form.date)).toBeHidden();
    await openInvestmentActivity(page, form.activity);
    await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
    await expect(preview).toHaveCount(0);
    await record.click();
    await expect(page.locator(form.date)).toBeHidden();

    expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
    expect(answered[1].key).toBe(answered[0].key);
    expect(await s.recorded()).toEqual(recorded);
  });
}

// Review of PR #217, round 4: the suggested cash account came from the holding
// the lost merger had emptied. Once the cached holdings were stale the account
// was blank, and choosing the same one again made it a different entry.
test('a lost merger keeps its suggested cash account once the holding is gone', async ({ page }) => {
  await page.clock.install();
  const s = await heldShares(page);
  const merger = previewFirst.find((form) => form.activity === 'cash-and-stock-merger')!;
  const answered = await loseFirstResponse(page, merger.path);
  const dialog = page.locator('form').filter({ has: page.locator(merger.date) });
  const record = dialog.getByRole('button', { name: merger.record, exact: true });
  const cash = page.locator('#merger-cash-account');

  await page.goto('/app/investments');
  await openInvestmentActivity(page, merger.activity);
  await page.locator(merger.date).fill(daysFromTodayISO(-2));
  await merger.fill(page, s);
  await dialog.getByRole('button', { name: merger.preview, exact: true }).click();
  await record.click();
  await expect(dialog.getByText(networkError)).toBeVisible();
  const recorded = await s.recorded();
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(page.locator(merger.date)).toBeHidden();

  await page.clock.fastForward(60_000);
  await openInvestmentActivity(page, merger.activity);
  await expect(page.locator(`#merger-holding option[value="${s.holdingKey}"]:not([disabled])`)).toHaveCount(0);
  await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
  await expect(cash).toHaveValue(String(s.cash.id));
  // Another account is another entry; the same one chosen by hand is this one.
  await cash.selectOption('');
  await expect(dialog.getByText(unresolvedNotice)).toHaveCount(0);
  await cash.selectOption(String(s.cash.id));
  await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
  await record.click();
  await expect(page.locator(merger.date)).toBeHidden();
  expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
  expect(await s.recorded()).toEqual(recorded);
});

// Review of PR #217, round 5: the account chosen in another activity since
// replaced the one the save was sent with, and nothing said how to get back.
for (const [lost, other] of [['cash-and-stock-merger', 'capital-return'], ['capital-return', 'cash-and-stock-merger']] as const) {
  test(`a lost ${lost} keeps its cash account when ${other} chose another one since`, async ({ page }) => {
    await page.clock.install();
    const s = await heldShares(page);
    const { csrfToken, currencyID } = await readyForLedger(page);
    const elsewhere = await createCashAccount(page, csrfToken, `Other cash ${Date.now()}`, currencyID, daysFromTodayISO(-20));
    const form = previewFirst.find(({ activity }) => activity === lost)!;
    const cashOf = (activity: string) => page.locator(activity === 'capital-return' ? '#capital-return-cash' : '#merger-cash-account');
    const answered = await loseFirstResponse(page, form.path);
    const dialog = page.locator('form').filter({ has: page.locator(form.date) });
    const record = dialog.getByRole('button', { name: form.record, exact: true });

    await page.goto('/app/investments');
    await openInvestmentActivity(page, lost);
    await page.locator(form.date).fill(daysFromTodayISO(-2));
    await form.fill(page, s);
    await dialog.getByRole('button', { name: form.preview, exact: true }).click();
    await record.click();
    await expect(dialog.getByText(networkError)).toBeVisible();
    const recorded = await s.recorded();
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.locator(form.date)).toBeHidden();

    await openInvestmentActivity(page, other);
    await cashOf(other).selectOption(String(elsewhere.id));
    await page.locator('form').filter({ has: cashOf(other) }).getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(cashOf(other)).toBeHidden();
    await page.clock.fastForward(60_000);

    await openInvestmentActivity(page, lost);
    await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
    await expect(cashOf(lost)).toHaveValue(String(s.cash.id));
    // An edit elsewhere in the form does not move it to the other account
    // (round 6), and typing the amount back finds the save again.
    const amount = page.locator(lost === 'capital-return' ? '#capital-return-amount' : '#merger-cash');
    await amount.fill('9.00');
    await expect(dialog.getByText(unresolvedNotice)).toHaveCount(0);
    await expect(cashOf(lost)).toHaveValue(String(s.cash.id));
    await amount.fill('8.00');
    await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
    // A choice made in this form still wins.
    await cashOf(lost).selectOption(String(elsewhere.id));
    await expect(dialog.getByText(unresolvedNotice)).toHaveCount(0);
    await expect(cashOf(lost)).toHaveValue(String(elsewhere.id));
    await cashOf(lost).selectOption(String(s.cash.id));
    await record.click();
    await expect(page.locator(form.date)).toBeHidden();
    expect(answered.map((answer) => [answer.status, answer.replayed])).toEqual([[201, undefined], [201, 'true']]);
    expect(await s.recorded()).toEqual(recorded);
  });
}

// Review of PR #217, round 6: the first save never reached the server, and the
// edited one was posted to the account chosen in the other activity.
for (const outcome of ['edited', 'refused'] as const) {
  test(`a return of capital ${outcome} after its save failed is recorded to the account it shows`, async ({ page }) => {
    const s = await heldShares(page);
    const { csrfToken, currencyID } = await readyForLedger(page);
    const elsewhere = await createCashAccount(page, csrfToken, `Other cash ${Date.now()}`, currencyID, daysFromTodayISO(-20));
    const form = previewFirst.find(({ activity }) => activity === 'capital-return')!;
    const dialog = page.locator('form').filter({ has: page.locator(form.date) });
    const record = dialog.getByRole('button', { name: form.record, exact: true });
    const preview = dialog.getByRole('button', { name: form.preview, exact: true });
    const cash = page.locator('#capital-return-cash');
    const sent: number[] = [];
    await page.route(`**${form.path}`, async (route) => {
      if (route.request().method() !== 'POST') return route.continue();
      sent.push((route.request().postDataJSON() as { cash_account_id: number }).cash_account_id);
      if (sent.length === 1) return route.abort('failed');
      if (sent.length === 2 && outcome === 'refused') {
        return route.fulfill({ status: 422, json: { error: { code: 'VALIDATION_FAILED', message: 'refused' } } });
      }
      return route.continue();
    });

    await page.goto('/app/investments');
    await openInvestmentActivity(page, form.activity);
    await page.locator(form.date).fill(daysFromTodayISO(-2));
    await form.fill(page, s);
    await preview.click();
    await record.click();
    await expect(dialog.getByText(networkError)).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.locator(form.date)).toBeHidden();
    await openInvestmentActivity(page, 'cash-and-stock-merger');
    await page.locator('#merger-cash-account').selectOption(String(elsewhere.id));
    await page.locator('form').filter({ has: page.locator('#merger-date') }).getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.locator('#merger-date')).toBeHidden();

    await openInvestmentActivity(page, form.activity);
    await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
    if (outcome === 'refused') {
      await record.click();
      await expect(dialog.getByText(unresolvedNotice)).toHaveCount(0);
    } else {
      await page.locator('#capital-return-amount').fill('9.00');
    }
    await expect(preview).toBeEnabled();
    await expect(cash).toHaveValue(String(s.cash.id));
    await preview.click();
    await record.click();
    await expect(page.locator(form.date)).toBeHidden();
    expect(new Set(sent)).toEqual(new Set([s.cash.id]));
    expect(await transactionCount(page, elsewhere.id)).toBe(0);
  });
}

// Review of PR #217, round 4: with the preview still open, Record was disabled
// at the cutoff and nothing said why.
test('a lost return of capital left open with its preview explains that it expired', async ({ page }) => {
  await page.clock.install();
  const s = await heldShares(page);
  const form = previewFirst.find(({ activity }) => activity === 'capital-return')!;
  const answered = await loseFirstResponse(page, form.path);
  const dialog = page.locator('form').filter({ has: page.locator(form.date) });
  const record = dialog.getByRole('button', { name: form.record, exact: true });

  await page.goto('/app/investments');
  await openInvestmentActivity(page, form.activity);
  await page.locator(form.date).fill(daysFromTodayISO(-2));
  await form.fill(page, s);
  await dialog.getByRole('button', { name: form.preview, exact: true }).click();
  await record.click();
  await expect(dialog.getByText(networkError)).toBeVisible();
  await expect(record).toBeEnabled();
  await page.clock.fastForward(6 * 24 * 60 * 60 * 1000);
  await expect(dialog.getByText(englishMessages.request_key_expired)).toBeVisible();
  await expect(record).toBeDisabled();
  expect(answered).toHaveLength(1);
});

test('an entry changed after a lost transfer previews again and is never recorded twice', async ({ page }) => {
  const s = await heldShares(page);
  const before = await transactionCount(page, s.source.id);
  const answered = await loseFirstResponse(page, '/api/v1/investments/transfers/external/out');
  const dialog = page.locator('form').filter({ has: page.locator('#external-transfer-out-date') });
  const record = dialog.getByRole('button', { name: englishMessages.investments_transfer_submit, exact: true });
  const preview = dialog.getByRole('button', { name: englishMessages.investments_transfer_internal_preview, exact: true });
  const quantity = page.locator('[id^="external-transfer-out-lot-"]');

  await page.goto('/app/investments');
  await openInvestmentActivity(page, 'external-transfer-out');
  await page.locator('#external-transfer-out-date').fill(daysFromTodayISO(-2));
  await page.locator('#external-transfer-out-source').selectOption(s.positionKey);
  await quantity.fill('1');
  await preview.click();
  await record.click();
  await expect(dialog.getByText(networkError)).toBeVisible();

  await quantity.fill('2');
  await expect(record).toHaveCount(0);
  await preview.click();
  await record.click();
  await expect(dialog.getByText(englishMessages.api_error_idempotency_key_reused)).toBeVisible();
  expect(answered.map((answer) => answer.status)).toEqual([201, 409]);
  expect(await transactionCount(page, s.source.id)).toBe(before + 1);

  // The original entry, typed back, still reaches its saved result.
  await quantity.fill('1');
  await expect(dialog.getByText(unresolvedNotice)).toBeVisible();
  await record.click();
  await expect(page.locator('#external-transfer-out-date')).toBeHidden();
  expect(answered[2]).toMatchObject({ status: 201, replayed: 'true' });
  expect(await transactionCount(page, s.source.id)).toBe(before + 1);
});
