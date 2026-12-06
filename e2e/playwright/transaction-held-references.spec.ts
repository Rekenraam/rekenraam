import { readFileSync } from 'node:fs';
import { expect, test, type Locator, type Page } from './support/fixtures';
import { apiJSON, ownerToday } from './support/api';
import { addDays } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';
import { test as ownedBookTest } from './support/owned-book';

const ruApp = JSON.parse(readFileSync(new URL('../../frontend/messages/app/ru.json', import.meta.url), 'utf8')) as Record<string, string>;
const ruSettings = JSON.parse(readFileSync(new URL('../../frontend/messages/settings/ru.json', import.meta.url), 'utf8')) as Record<string, string>;

type Stored = {
  version_id: number;
  description: string;
  journal_entries: Array<{
    entry_date: string;
    postings: Array<{
      line_key: string; account_id: number; account_system_role: string | null;
      quantity_value: string; quantity_scale: number; commodity_id: number;
    }>;
  }>;
};

/** The owner's postings with their days: what an unrelated edit must keep exactly.
 *  The transfer_clearing bridge between posting days is the server's to rebuild. */
function ownerLines(stored: Stored) {
  return stored.journal_entries
    .flatMap((entry) => entry.postings.filter((p) => !p.account_system_role).map((p) => ({
      day: entry.entry_date, line: p.line_key, account: p.account_id, value: p.quantity_value, scale: p.quantity_scale, commodity: p.commodity_id
    })))
    .sort((a, b) => a.line.localeCompare(b.line));
}

/** The text of the option a select shows. */
const shown = (select: Locator) => select.locator('option:checked');

/**
 * Records the editor's `/categories` and `/accounts` responses until `freeze`,
 * then keeps serving those bodies: the cache a long-open tab would hold after
 * a category or account was retired.
 */
async function cacheCatalogs(page: Page) {
  const catalogs = new Map<string, string>();
  let frozen = false;
  await page.route((url) => url.pathname === '/api/v1/categories' || url.pathname === '/api/v1/accounts', async (route) => {
    const key = route.request().url();
    const kept = catalogs.get(key);
    if (frozen && kept !== undefined) {
      await route.fulfill({ status: 200, contentType: 'application/json', body: kept });
      return;
    }
    const response = await route.fetch();
    if (!frozen) catalogs.set(key, await response.text());
    await route.fulfill({ response });
  });
  return {
    /** Waits until both catalogs are recorded, then serves only those. */
    async freeze() {
      const recorded = () => [...catalogs.keys()].map((url) => new URL(url).pathname);
      await expect.poll(recorded).toEqual(expect.arrayContaining(['/api/v1/categories', '/api/v1/accounts']));
      frozen = true;
    }
  };
}

/** Opens the spec's own transaction in the editor through its owned link, not
 *  by scanning the shared worker book's list (bug class 67). */
async function openEditor(page: Page, id: number, editLabel = 'Edit', actionsLabel = 'Actions'): Promise<Locator> {
  await page.goto(`/app/ledger/transactions?transaction_id=${id}`);
  const edit = page.getByRole('complementary', { name: actionsLabel });
  await edit.getByRole('button', { name: editLabel, exact: true }).click();
  return edit;
}

// https://github.com/Rekenraam/rekenraam/issues/83: a category disabled, or an account closed and archived, after an entry
// was made is still what its postings hold. The editor names it, with its
// status, where the entry holds it; an unrelated edit saves the same journal;
// the owner can replace it with an active choice; and no new entry or other
// line is offered it.
test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 900 } });

  test('[acceptance] an edit shows and keeps a disabled category and an archived account', async ({ page }) => {
    test.setTimeout(120_000);
    const { csrfToken, currencyID } = await readyForLedger(page);
    const suffix = Date.now();
    const today = await ownerToday(page);
    const madeOn = addDays(today, -3);
    const savingsDay = addDays(today, -2);
    const opened = addDays(today, -30);
    const wallet = await createCashAccount(page, csrfToken, `Held wallet ${suffix}`, currencyID, opened);
    const savings = await createCashAccount(page, csrfToken, `Held savings ${suffix}`, currencyID, opened);
    const spare = await createCashAccount(page, csrfToken, `Held spare ${suffix}`, currencyID, opened);
    const categoryName = `Held meals ${suffix}`;
    const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: categoryName, category_type: 'expense' });
    const simpleDescription = `Held simple ${suffix}`;
    const splitDescription = `Held split ${suffix}`;
    const simple = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: madeOn, status: 'posted', description: simpleDescription,
      journal_entries: [{ entry_date: madeOn, postings: [
        { account_id: wallet.id, commodity_id: currencyID, quantity_value: '-1250', quantity_scale: 2 },
        { account_id: category.id, commodity_id: currencyID, quantity_value: '1250', quantity_scale: 2 }
      ] }]
    });
    // The savings line posts a day later than the entry: its own posting day.
    const split = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: madeOn, status: 'posted', description: splitDescription,
      journal_entries: [{ entry_date: madeOn, postings: [
        { account_id: wallet.id, commodity_id: currencyID, quantity_value: '-2000', quantity_scale: 2 },
        { account_id: category.id, commodity_id: currencyID, quantity_value: '1500', quantity_scale: 2 },
        { account_id: savings.id, commodity_id: currencyID, quantity_value: '500', quantity_scale: 2, posted_on: savingsDay }
      ] }]
    });
    await apiJSON(page, 'POST', `/api/v1/categories/${category.id}/disable`, csrfToken, { effective_from: addDays(today, -1) });
    await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/close`, csrfToken, { closed_on: savingsDay });
    await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/archive`, csrfToken, {});

    const read = (id: number) => apiJSON<Stored>(page, 'GET', `/api/v1/transactions/${id}`);
    const categoryLabel = `${categoryName} (archived)`;
    const savingsLabel = `${savings.name} (archived)`;
    const edit = page.getByRole('complementary', { name: 'Actions' });
    const open = async (id: number) => {
      await openEditor(page, id);
      await expect(edit.getByRole('heading', { name: 'Edit transaction' })).toBeVisible();
    };
    const save = async (id: number) => {
      const before = (await read(id)).version_id;
      await edit.getByRole('button', { name: 'Save transaction' }).click();
      await expect.poll(async () => (await read(id)).version_id).not.toBe(before);
      // Saving opens the detail panel, which covers the list on a phone.
      await page.getByRole('button', { name: 'Close', exact: true }).click();
    };
    // Simple: the category is named with its status, and a description edit
    // saves the same lines, accounts, days and amounts.
    const simpleLines = ownerLines(await read(simple.id));
    await open(simple.id);
    await expect(edit.getByText(categoryLabel, { exact: true })).toBeVisible();
    await expect(edit.getByText(String(category.id), { exact: true })).toHaveCount(0);
    await edit.getByLabel('Description').fill(`${simpleDescription} edited`);
    await save(simple.id);
    expect(ownerLines(await read(simple.id))).toEqual(simpleLines);

    // To the split and back: the category line names it, and the simple form
    // takes it back without replacing it.
    await open(simple.id);
    await edit.getByRole('button', { name: 'Use split entry' }).click();
    const lines = edit.getByRole('combobox', { name: 'Account', exact: true });
    await expect(lines).toHaveCount(2);
    await expect(lines.nth(1)).toHaveValue(String(category.id));
    await expect(shown(lines.nth(1))).toHaveText(categoryLabel);
    await edit.getByRole('button', { name: 'Use simple entry' }).click();
    await expect(edit.getByText(categoryLabel, { exact: true })).toBeVisible();
    await edit.getByLabel('Description').fill(simpleDescription);
    await save(simple.id);
    expect(ownerLines(await read(simple.id))).toEqual(simpleLines);

    // An ineligible change still meets the dated rules: the category is
    // disabled on the new date, so the save is refused and nothing changes.
    await open(simple.id);
    const unchanged = await read(simple.id);
    await edit.getByLabel('Date', { exact: true }).fill(today);
    await edit.getByRole('button', { name: 'Save transaction' }).click();
    await expect(edit.getByRole('alert')).toBeVisible();
    expect((await read(simple.id)).version_id).toBe(unchanged.version_id);
    await edit.getByRole('button', { name: 'Cancel', exact: true }).first().click();

    // Split: each held account on its own line, with its status and its
    // posting day; no other line offers it; an unrelated edit keeps it all.
    const splitLines = ownerLines(await read(split.id));
    await open(split.id);
    await expect(lines).toHaveCount(3);
    await expect(lines.nth(0)).toHaveValue(String(wallet.id));
    await expect(lines.nth(1)).toHaveValue(String(category.id));
    await expect(shown(lines.nth(1))).toHaveText(categoryLabel);
    await expect(lines.nth(2)).toHaveValue(String(savings.id));
    await expect(shown(lines.nth(2))).toHaveText(savingsLabel);
    await expect(edit.getByLabel('Posted on')).toHaveValue(savingsDay);
    for (const name of [categoryName, savings.name]) {
      await expect(lines.nth(0).locator('option', { hasText: name })).toHaveCount(0);
    }
    await expect(lines.nth(1).locator('option', { hasText: savings.name })).toHaveCount(0);
    await edit.getByLabel('Description').fill(`${splitDescription} edited`);
    await save(split.id);
    expect(ownerLines(await read(split.id))).toEqual(splitLines);

    // The owner replaces the archived account with an active one; the line
    // keeps its identity and day, and stops offering the archived account.
    await open(split.id);
    await lines.nth(2).selectOption(String(spare.id));
    await expect(lines.nth(2).locator('option', { hasText: savings.name })).toHaveCount(0);
    await save(split.id);
    const savingsLine = splitLines.find((line) => line.account === savings.id)!;
    expect(ownerLines(await read(split.id))).toEqual(
      splitLines.map((line) => (line.line === savingsLine.line ? { ...line, account: spare.id } : line))
    );

    // A new entry offers neither the disabled category nor the archived account.
    await page.getByRole('button', { name: 'New transaction' }).click();
    const entry = page.getByRole('region', { name: 'New transaction', exact: true });
    await entry.getByRole('combobox', { name: 'Category', exact: true }).fill(String(suffix));
    await expect(entry.getByRole('listbox', { name: 'Category', exact: true }).getByRole('option', { name: categoryName })).toHaveCount(0);
    await entry.getByRole('button', { name: 'Use split entry' }).click();
    await expect(entry.getByRole('combobox', { name: 'Account', exact: true }).first().locator('option', { hasText: spare.name })).toHaveCount(1);
    for (const name of [categoryName, savings.name]) {
      await expect(entry.locator('option', { hasText: name })).toHaveCount(0);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });
});

// The status is the owner's language, not English appended to a name.
test('a disabled category on an existing entry is named in the owner\'s language', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const today = await ownerToday(page);
  const madeOn = addDays(today, -3);
  const wallet = await createCashAccount(page, csrfToken, `Held ru wallet ${suffix}`, currencyID, addDays(today, -30));
  const categoryName = `Held ru meals ${suffix}`;
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: categoryName, category_type: 'expense' });
  const created = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: madeOn, status: 'posted', description: `Held ru ${suffix}`,
    journal_entries: [{ entry_date: madeOn, postings: [
      { account_id: wallet.id, commodity_id: currencyID, quantity_value: '-700', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '700', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'POST', `/api/v1/categories/${category.id}/disable`, csrfToken, { effective_from: addDays(today, -1) });

  await page.evaluate(() => localStorage.setItem('PARAGLIDE_LOCALE', 'ru'));
  const edit = await openEditor(page, created.id, ruSettings.transactions_panel_edit, ruSettings.transactions_detail_actions);
  await expect(edit.getByText(ruApp.transactions_reference_archived.replace('{name}', categoryName), { exact: true })).toBeVisible();
});

// The editor's catalogs are cached, so one can be older than the transaction
// read: here it still lists the category and the account active after both
// were retired. The status the transaction reports wins: each is named with
// it, and no other line or new choice offers it.
test('a cached catalog that still lists a retired category and account active does not hide their status', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const today = await ownerToday(page);
  const madeOn = addDays(today, -3);
  const opened = addDays(today, -30);
  const wallet = await createCashAccount(page, csrfToken, `Stale wallet ${suffix}`, currencyID, opened);
  const savings = await createCashAccount(page, csrfToken, `Stale savings ${suffix}`, currencyID, opened);
  const categoryName = `Stale meals ${suffix}`;
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: categoryName, category_type: 'expense' });
  const post = (description: string, postings: Array<{ account_id: number; quantity_value: string }>) =>
    apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: madeOn, status: 'posted', description,
      journal_entries: [{ entry_date: madeOn, postings: postings.map((p) => ({ ...p, commodity_id: currencyID, quantity_scale: 2 })) }]
    });
  const simple = await post(`Stale simple ${suffix}`, [
    { account_id: wallet.id, quantity_value: '-900' }, { account_id: category.id, quantity_value: '900' }
  ]);
  const split = await post(`Stale split ${suffix}`, [
    { account_id: wallet.id, quantity_value: '-1000' }, { account_id: category.id, quantity_value: '600' },
    { account_id: savings.id, quantity_value: '400' }
  ]);

  const catalogs = await cacheCatalogs(page);
  let edit = await openEditor(page, split.id);
  await expect(edit.getByRole('heading', { name: 'Edit transaction' })).toBeVisible();
  await catalogs.freeze();
  await apiJSON(page, 'POST', `/api/v1/categories/${category.id}/disable`, csrfToken, { effective_from: addDays(today, -1) });
  await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/close`, csrfToken, { closed_on: addDays(today, -1) });
  await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/archive`, csrfToken, {});

  edit = await openEditor(page, split.id);
  const lines = edit.getByRole('combobox', { name: 'Account', exact: true });
  await expect(lines).toHaveCount(3);
  await expect(lines.nth(1)).toHaveValue(String(category.id));
  await expect(shown(lines.nth(1))).toHaveText(`${categoryName} (archived)`);
  await expect(lines.nth(2)).toHaveValue(String(savings.id));
  await expect(shown(lines.nth(2))).toHaveText(`${savings.name} (archived)`);
  for (const name of [categoryName, savings.name]) {
    await expect(lines.nth(0).locator('option', { hasText: name })).toHaveCount(0);
  }

  edit = await openEditor(page, simple.id);
  await expect(edit.getByText(`${categoryName} (archived)`, { exact: true })).toBeVisible();
  await edit.getByRole('button', { name: 'Clear selection' }).click();
  await edit.getByRole('combobox', { name: 'Category', exact: true }).fill(String(suffix));
  await expect(edit.getByRole('listbox', { name: 'Category', exact: true }).getByRole('option', { name: categoryName })).toHaveCount(0);
});

// Bug class 97: a line's archived account keeps its status, and an active
// account the owner named exactly like that label does not make two choices
// read the same; the held one is numbered instead.
test('an archived split line never reads like an active account named the same', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const today = await ownerToday(page);
  const madeOn = addDays(today, -3);
  const opened = addDays(today, -30);
  const wallet = await createCashAccount(page, csrfToken, `Echo wallet ${suffix}`, currencyID, opened);
  const savings = await createCashAccount(page, csrfToken, `Echo savings ${suffix}`, currencyID, opened);
  const spare = await createCashAccount(page, csrfToken, `Echo spare ${suffix}`, currencyID, opened);
  const split = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: madeOn, status: 'posted', description: `Echo split ${suffix}`,
    journal_entries: [{ entry_date: madeOn, postings: [
      { account_id: wallet.id, quantity_value: '-1000' }, { account_id: spare.id, quantity_value: '600' },
      { account_id: savings.id, quantity_value: '400' }
    ].map((p) => ({ ...p, commodity_id: currencyID, quantity_scale: 2 })) }]
  });
  await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/close`, csrfToken, { closed_on: addDays(today, -1) });
  await apiJSON(page, 'POST', `/api/v1/accounts/${savings.id}/archive`, csrfToken, {});
  const echo = await createCashAccount(page, csrfToken, `Echo savings ${suffix} (archived)`, currencyID, opened);

  const edit = await openEditor(page, split.id);
  const line = edit.getByRole('combobox', { name: 'Account', exact: true }).nth(2);
  await expect(line).toHaveValue(String(savings.id));
  const options = line.locator('option', { hasText: `Echo savings ${suffix}` });
  await expect(options).toHaveCount(2);
  const texts = await options.allTextContents();
  expect(texts.map((text) => text.trim())).toContain(`Echo savings ${suffix} (archived)`);
  expect(new Set(texts.map((text) => text.trim().toLowerCase())).size).toBe(2);
  await expect(shown(line)).toHaveText(`Echo savings ${suffix} (archived) (#${savings.id})`);
  await expect(line.locator(`option[value="${echo.id}"]`)).toHaveText(`Echo savings ${suffix} (archived)`);
});

// The same cached catalog must not supply a retired Bank fees category as the
// default for a new transfer fee. The fee category is book-wide, so the test
// retires it in a book of its own.
ownedBookTest('a cached catalog does not supply a retired Bank fees category for a new transfer fee', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const today = await ownerToday(page);
  const madeOn = addDays(today, -3);
  const opened = addDays(today, -30);
  const wallet = await createCashAccount(page, csrfToken, 'Fee wallet', currencyID, opened);
  const savings = await createCashAccount(page, csrfToken, 'Fee savings', currencyID, opened);
  const { categories } = await apiJSON<{ categories: Array<{ id: number; builtin_key: string | null }> }>(page, 'GET', '/api/v1/categories');
  const bankFees = categories.find((c) => c.builtin_key === 'expense.financial.bank_fees')!;
  const charge = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: madeOn, status: 'posted', description: 'Fee history',
    journal_entries: [{ entry_date: madeOn, postings: [
      { account_id: wallet.id, commodity_id: currencyID, quantity_value: '-500', quantity_scale: 2 },
      { account_id: bankFees.id, commodity_id: currencyID, quantity_value: '500', quantity_scale: 2 }
    ] }]
  });
  const catalogs = await cacheCatalogs(page);
  let edit = await openEditor(page, charge.id);
  await expect(edit.getByText('Bank Fees', { exact: true })).toBeVisible();
  await catalogs.freeze();
  await apiJSON(page, 'POST', `/api/v1/categories/${bankFees.id}/disable`, csrfToken, { effective_from: addDays(today, -1) });

  const before = (await apiJSON<{ version_id: number }>(page, 'GET', `/api/v1/transactions/${charge.id}`)).version_id;
  edit = await openEditor(page, charge.id);
  await expect(edit.getByText('Bank Fees (archived)', { exact: true })).toBeVisible();
  await edit.getByRole('button', { name: 'Transfer between accounts', exact: true }).click();
  await edit.getByRole('combobox', { name: 'To account', exact: true }).selectOption({ label: savings.name });
  await edit.getByLabel('Amount', { exact: true }).fill('5.00');
  await edit.getByLabel('Fee (optional)', { exact: true }).fill('1.00');
  await edit.getByRole('button', { name: 'Save transaction', exact: true }).click();
  const refusal = edit.getByText('There is no Bank fees category to record the fee on.');
  await expect(refusal).toBeVisible();
  expect((await apiJSON<{ version_id: number }>(page, 'GET', `/api/v1/transactions/${charge.id}`)).version_id).toBe(before);

  // The switch to the split applies the same check: it does not open a split
  // without the fee. The Transfer form stays, with the fee as typed.
  await edit.getByRole('button', { name: 'Use split entry', exact: true }).click();
  await expect(refusal).toBeVisible();
  await expect(edit.getByLabel('Fee (optional)', { exact: true })).toHaveValue('1.00');
  await expect(edit.getByRole('combobox', { name: 'Account', exact: true })).toHaveCount(0);
  await edit.getByRole('button', { name: 'Save transaction', exact: true }).click();
  await expect(refusal).toBeVisible();
  expect((await apiJSON<{ version_id: number }>(page, 'GET', `/api/v1/transactions/${charge.id}`)).version_id).toBe(before);
  // An unreadable fee is not dropped by the switch either.
  await edit.getByLabel('Fee (optional)', { exact: true }).fill('1.0x');
  await edit.getByRole('button', { name: 'Use split entry', exact: true }).click();
  await expect(edit.getByText('Enter a fee greater than zero, or leave it empty.')).toBeVisible();
  await expect(edit.getByLabel('Fee (optional)', { exact: true })).toHaveValue('1.0x');
});
