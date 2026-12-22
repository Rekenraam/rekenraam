import type { APIResponse, Locator, Page, Request, Route } from '@playwright/test';
import { expect, test } from './support/owned-book';
import { apiJSON, ownerToday } from './support/api';
import { seedBulkPayees } from './support/bulk-payees';
import { createCashAccount, readyForLedger } from './support/ledger';

const suggestionPath = '/api/v1/payees/suggestions';

async function openExpense(page: Page, account: string, category: string) {
  await page.getByRole('list', { name: 'Shortcuts', exact: true }).getByRole('button', { name: 'New transaction', exact: true }).click();
  const entry = page.getByRole('dialog', { name: 'New transaction', exact: true });
  await entry.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account });
  await entry.getByLabel('Amount', { exact: true }).fill('4.50');
  await entry.getByRole('combobox', { name: 'Category', exact: true }).fill(category);
  await entry.getByRole('listbox', { name: 'Category', exact: true }).getByText(category, { exact: true }).click();
  return entry;
}

function saveButton(entry: Locator) {
  return entry.getByRole('button', { name: 'Save transaction', exact: true });
}

async function submitDespiteDisabledButton(entry: Locator) {
  const form = entry.locator('form');
  const dispatched = await form.evaluate((element) => {
    const formElement = element as HTMLFormElement;
    let submitted = false;
    const observe = () => { submitted = true; };
    formElement.addEventListener('submit', observe);
    formElement.requestSubmit();
    formElement.removeEventListener('submit', observe);
    return submitted;
  });
  expect(dispatched).toBe(true);
  await expect(form).toHaveAttribute('aria-busy', 'false');
}

async function expectLinkedSave(page: Page, entry: Locator, payeeID: number, action: Locator) {
  const saved = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/transactions' && response.request().method() === 'POST'
  );
  await action.click();
  const response = await saved;
  expect(response.status()).toBe(201);
  const transaction = await response.json() as { id: number; payee_id: number };
  expect(transaction.payee_id).toBe(payeeID);
  await expect(entry).toHaveCount(0);
  return transaction.id;
}

test.describe('on a touch phone', () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test('keyboard and touch select Vendor 2000 beyond the legacy payee list', async ({ page, ownedBookDatabasePath }) => {
    const { csrfToken, currencyID } = await readyForLedger(page);
    const account = await createCashAccount(page, csrfToken, 'Payee lookup checking', currencyID);
    const category = await apiJSON<{ name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
      name: 'Payee lookup expense', category_type: 'expense'
    });
    await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Zz existing payee' });
    seedBulkPayees(ownedBookDatabasePath, 2000);
    const target = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Vendor 2000' });
    await page.goto('/app');

    const transactionIDs: number[] = [];
    for (const selection of ['keyboard', 'touch'] as const) {
      const entry = await openExpense(page, account.name, category.name);
      const field = entry.getByRole('combobox', { name: 'Payee', exact: true });
      await field.fill('vendor 2000');
      const option = entry.getByRole('option', { name: target.name, exact: true });
      await expect(option).toBeVisible();
      if (selection === 'touch') {
        await option.tap();
      } else {
        await field.press('ArrowDown');
        await expect(option).toHaveAttribute('aria-selected', 'true');
        await field.press('Enter');
      }
      await expect(field).toHaveValue(target.name);
      await expect(option).toHaveCount(0);
      transactionIDs.push(await expectLinkedSave(page, entry, target.id, saveButton(entry)));
    }

    const nearMatch = await openExpense(page, account.name, category.name);
    await nearMatch.getByRole('combobox', { name: 'Payee', exact: true }).fill('Vendr 2000');
    await saveButton(nearMatch).click();
    const confirmation = nearMatch.getByRole('group', { name: 'No payee is named “Vendr 2000” yet.' });
    await expect(confirmation).toBeVisible();
    transactionIDs.push(await expectLinkedSave(page, nearMatch, target.id, confirmation.getByRole('button', { name: target.name, exact: true })));

    // Renamed, the payee is offered under its current name only, and saved
    // transactions keep the name they recorded.
    const renamed = 'Vendor renamed 2000';
    await apiJSON(page, 'PATCH', `/api/v1/payees/${target.id}`, csrfToken, { name: renamed });
    await page.reload();
    const entry = await openExpense(page, account.name, category.name);
    await entry.getByRole('combobox', { name: 'Payee', exact: true }).fill(target.name);
    await expect(entry.getByRole('listbox', { name: 'Payee' })).toBeVisible();
    await expect(entry.getByRole('option', { name: target.name, exact: true })).toHaveCount(0);
    await entry.getByRole('combobox', { name: 'Payee', exact: true }).fill(renamed);
    await expect(entry.getByRole('option', { name: renamed, exact: true })).toBeVisible();
    for (const id of transactionIDs) {
      const saved = await apiJSON(page, 'GET', `/api/v1/transactions/${id}`);
      expect(saved).toMatchObject({ payee_id: target.id, payee_name: target.name });
    }

    const longName = 'V'.repeat(200);
    await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name: longName });
    await entry.getByRole('combobox', { name: 'Payee', exact: true }).fill(longName);
    const longOption = entry.getByRole('option', { name: longName, exact: true });
    await expect(longOption).toBeVisible();
    const { scrollWidth, clientWidth } = await longOption.evaluate((option) => ({
      scrollWidth: option.scrollWidth,
      clientWidth: option.clientWidth
    }));
    expect(scrollWidth).toBeLessThanOrEqual(clientWidth);
  });
});

test('pending and failed payee lookups stop a new-payee confirmation until retry succeeds', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Lookup retry checking', currencyID);
  const category = await apiJSON<{ name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Lookup retry expense', category_type: 'expense'
  });
  const payee = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Market Hall' });
  await page.goto('/app');
  const entry = await openExpense(page, account.name, category.name);
  const field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  await field.fill(payee.name);
  const previousOption = entry.getByRole('option', { name: payee.name, exact: true });
  await expect(previousOption).toBeVisible();

  const typedName = 'Markt Hall';
  let releaseFailure!: () => void;
  const failure = new Promise<void>((resolve) => { releaseFailure = resolve; });
  await page.route(`**${suggestionPath}?*`, async (route) => {
    if (new URL(route.request().url()).searchParams.get('q') !== typedName) return route.fallback();
    await failure;
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  const request = page.waitForRequest((request) => new URL(request.url()).pathname === suggestionPath);
  const writes: string[] = [];
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname;
    if (request.method() === 'POST' && ['/api/v1/transactions', '/api/v1/payees'].includes(path)) writes.push(path);
  });
  await field.fill(typedName);
  await request;

  const confirmation = entry.getByRole('group', { name: `No payee is named “${typedName}” yet.` });
  try {
    await expect(entry.getByText('Searching payees…')).toBeVisible();
    await expect(previousOption).toHaveCount(0);
    await expect(saveButton(entry)).toBeDisabled();
    await submitDespiteDisabledButton(entry);
    await expect(confirmation).toHaveCount(0);
  } finally {
    releaseFailure();
  }

  await expect(entry.getByText('Could not search payees.', { exact: true })).toBeVisible();
  await expect(saveButton(entry)).toBeDisabled();
  await submitDespiteDisabledButton(entry);
  await expect(confirmation).toHaveCount(0);
  expect(writes).toEqual([]);

  await entry.getByRole('button', { name: 'Retry', exact: true }).click();
  await saveButton(entry).click();
  await expect(confirmation.getByRole('button', { name: payee.name, exact: true })).toBeVisible();
  await expectLinkedSave(page, entry, payee.id, confirmation.getByRole('button', { name: payee.name, exact: true }));
  expect(writes).toEqual(['/api/v1/transactions']);
});

// An empty payee field offers the payees used most, and typed suggestions
// that match equally come in order of use
// (https://github.com/Rekenraam/rekenraam/issues/182).
test('an empty payee field lists recent payees and typed suggestions follow use', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Recent payee checking', currencyID);
  const category = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Recent payee expense', category_type: 'expense'
  });
  const payees: Record<string, { id: number; name: string }> = {};
  for (const name of ['Albert Heijn', 'Auchan', 'Aldi']) {
    payees[name] = await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name });
  }
  const today = await ownerToday(page);
  const use = (name: string) => apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today,
    payee_id: payees[name].id,
    journal_entries: [{
      entry_date: today,
      postings: [
        { account_id: account.id, quantity_value: '-450', quantity_scale: 2, commodity_id: currencyID },
        { account_id: category.id, quantity_value: '450', quantity_scale: 2, commodity_id: currencyID }
      ]
    }]
  });
  await use('Auchan');
  await use('Auchan');
  await use('Albert Heijn');
  await page.goto('/app');

  // Alphabetically Albert Heijn would come first; Auchan is used more. Aldi
  // was never used, so the empty field leaves it out.
  const entry = await openExpense(page, account.name, category.name);
  const field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  const options = entry.getByRole('listbox', { name: 'Payee', exact: true }).getByRole('option');
  await field.focus();
  await expect(options).toHaveText(['Auchan', 'Albert Heijn']);
  await expect(field).toHaveAttribute('aria-expanded', 'true');

  await field.fill('A');
  await expect(options).toHaveText(['Auchan', 'Albert Heijn', 'Aldi']);

  await field.fill('');
  await expect(options).toHaveText(['Auchan', 'Albert Heijn']);
  await field.press('ArrowDown');
  await expect(options.first()).toHaveAttribute('aria-selected', 'true');
  await field.press('Enter');
  await expect(field).toHaveValue('Auchan');
  await expect(options).toHaveCount(0);
  await expectLinkedSave(page, entry, payees.Auchan.id, saveButton(entry));
});

// A save changes which payees are recent, so the next entry's empty field
// asks again; while it does, the highlighted payee stays the one Enter
// chooses, wherever the refreshed list puts it (#182 review).
test('a save refreshes the recent payees and a refresh keeps the highlighted payee', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Refresh payee checking', currencyID);
  const category = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Refresh payee expense', category_type: 'expense'
  });
  const albert = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Albert Heijn' });
  const auchan = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Auchan' });
  const today = await ownerToday(page);
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today,
    payee_id: albert.id,
    journal_entries: [{
      entry_date: today,
      postings: [
        { account_id: account.id, quantity_value: '-450', quantity_scale: 2, commodity_id: currencyID },
        { account_id: category.id, quantity_value: '450', quantity_scale: 2, commodity_id: currencyID }
      ]
    }]
  });
  await page.goto('/app');

  const listed = (entry: Locator) => entry.getByRole('listbox', { name: 'Payee', exact: true }).getByRole('option');
  const saveAuchan = async (before: string[]) => {
    const entry = await openExpense(page, account.name, category.name);
    const field = entry.getByRole('combobox', { name: 'Payee', exact: true });
    await field.focus();
    await expect(listed(entry)).toHaveText(before);
    await field.fill('Auchan');
    await entry.getByRole('option', { name: 'Auchan', exact: true }).click();
    await expectLinkedSave(page, entry, auchan.id, saveButton(entry));
  };
  // Auchan's first use joins the list the next entry shows; with equal use,
  // the names decide. Its second use puts it first.
  await saveAuchan(['Albert Heijn']);
  await saveAuchan(['Albert Heijn', 'Auchan']);

  let releaseRefresh!: () => void;
  const refreshHeld = new Promise<void>((resolve) => { releaseRefresh = resolve; });
  await page.route(`**${suggestionPath}`, async (route) => {
    await refreshHeld;
    await route.fallback();
  }, { times: 1 });
  const entry = await openExpense(page, account.name, category.name);
  const field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  const refresh = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === suggestionPath && !url.searchParams.has('q');
  });
  try {
    await field.focus();
    // The list from before the save stays while the refresh is pending.
    await expect(listed(entry)).toHaveText(['Albert Heijn', 'Auchan']);
    await field.press('ArrowDown');
    await expect(listed(entry).first()).toHaveAttribute('aria-selected', 'true');
  } finally {
    releaseRefresh();
  }
  await refresh;
  await expect(listed(entry)).toHaveText(['Auchan', 'Albert Heijn']);
  await expect(entry.getByRole('option', { name: 'Albert Heijn', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(field).toHaveAttribute('aria-activedescendant', await entry.getByRole('option', { name: 'Albert Heijn', exact: true }).getAttribute('id') ?? '');
  await field.press('Enter');
  await expect(field).toHaveValue('Albert Heijn');
  await expectLinkedSave(page, entry, albert.id, saveButton(entry));
});

// Three ways the recent list could offer a payee it should not (#182 review
// round 2): an answer requested before a save landing after it, Enter after
// the highlighted payee left the list, and a failed refresh.
test('the recent payees never offer an answer the latest read does not back', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Truthful payee checking', currencyID);
  const category = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Truthful payee expense', category_type: 'expense'
  });
  const albert = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Albert Heijn' });
  const auchan = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Auchan' });
  const today = await ownerToday(page);
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today,
    payee_id: albert.id,
    journal_entries: [{
      entry_date: today,
      postings: [
        { account_id: account.id, quantity_value: '-450', quantity_scale: 2, commodity_id: currencyID },
        { account_id: category.id, quantity_value: '450', quantity_scale: 2, commodity_id: currencyID }
      ]
    }]
  });
  await page.goto('/app');
  const listed = (entry: Locator) => entry.getByRole('listbox', { name: 'Payee', exact: true }).getByRole('option');
  const isRecentRead = (url: string) => {
    const parsed = new URL(url);
    return parsed.pathname === suggestionPath && !parsed.searchParams.has('q');
  };
  // Lets the next recent-list read reach the server at once but holds its
  // reply until released, then answers with what answer makes of it.
  const holdRecentRead = async (answer: (route: Route, response: APIResponse) => Promise<void>) => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const requested = page.waitForRequest((request) => isRecentRead(request.url()));
    await page.route(`**${suggestionPath}`, async (route) => {
      const response = await route.fetch();
      await held;
      // A read the app cancelled has nothing left to answer.
      await answer(route, response).catch(() => undefined);
    }, { times: 1 });
    return { release, requested };
  };

  // 1. The first read has its answer, from before the save, still in flight
  // when Auchan's first use is saved. Closing the editor cancels that read;
  // the race with an editor still mounted is refreshPayeeSuggestions's unit
  // test.
  const first = await holdRecentRead((route, response) => route.fulfill({ response }));
  let entry = await openExpense(page, account.name, category.name);
  let field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  await field.focus();
  await first.requested;
  await field.fill('Auchan');
  await entry.getByRole('option', { name: 'Auchan', exact: true }).click();
  await expectLinkedSave(page, entry, auchan.id, saveButton(entry));
  first.release();

  // The next entry asks again and sees the save. With equal use, the names
  // decide the order.
  entry = await openExpense(page, account.name, category.name);
  field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  await field.focus();
  await expect(listed(entry)).toHaveText(['Albert Heijn', 'Auchan']);
  await field.press('ArrowDown');
  await field.press('Enter');
  await expectLinkedSave(page, entry, albert.id, saveButton(entry));

  // 2. Albert Heijn is highlighted when a refresh takes it off the list:
  // Enter clears the highlight and saves nothing, even held down.
  const removal = await holdRecentRead(async (route, response) => {
    const body = await response.json() as { payees: { name: string }[] };
    await route.fulfill({ response, json: { payees: body.payees.filter((payee) => payee.name !== albert.name) } });
  });
  const writes: string[] = [];
  const recordWrite = (request: Request) => {
    if (request.method() === 'POST') writes.push(new URL(request.url()).pathname);
  };
  page.on('request', recordWrite);
  entry = await openExpense(page, account.name, category.name);
  field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  const removed = page.waitForResponse((response) => isRecentRead(response.url()));
  try {
    await field.focus();
    await removal.requested;
    await expect(listed(entry)).toHaveText(['Albert Heijn', 'Auchan']);
    await field.press('ArrowDown');
    await expect(listed(entry).first()).toHaveAttribute('aria-selected', 'true');
  } finally {
    removal.release();
  }
  await removed;
  await expect(listed(entry)).toHaveText(['Auchan']);
  // Held down: the second keydown is an auto-repeat of the same press.
  await page.keyboard.down('Enter');
  await page.keyboard.down('Enter');
  await page.keyboard.up('Enter');
  await expect(entry).toBeVisible();
  await expect(field).toHaveValue('');
  await expect(listed(entry)).toHaveText(['Auchan']);
  await expect(listed(entry).first()).toHaveAttribute('aria-selected', 'false');
  expect(writes).toEqual([]);
  page.off('request', recordWrite);
  await field.press('ArrowDown');
  await field.press('Enter');
  await expectLinkedSave(page, entry, auchan.id, saveButton(entry));

  // 3. A refresh that fails leaves nothing to choose, as a failed first load
  // does, rather than the list from before the save.
  const failure = await holdRecentRead((route) =>
    route.fulfill({ status: 500, json: { error: { code: 'INTERNAL', message: 'Try again' } } })
  );
  entry = await openExpense(page, account.name, category.name);
  field = entry.getByRole('combobox', { name: 'Payee', exact: true });
  const failed = page.waitForResponse((response) => isRecentRead(response.url()));
  try {
    await field.focus();
    await failure.requested;
    // The answer from before the save stays on show while the refresh runs.
    await expect(listed(entry)).toHaveText(['Auchan']);
  } finally {
    failure.release();
  }
  expect((await failed).status()).toBe(500);
  await expect(entry.getByRole('listbox', { name: 'Payee', exact: true })).toHaveCount(0);
  await expect(field).toHaveAttribute('aria-expanded', 'false');
});
