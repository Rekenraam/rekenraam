import { expect, test } from './support/owned-book';
import { apiJSON, ownerToday } from './support/api';
import { seedBulkPayees } from './support/bulk-payees';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

const batchPath = '/api/v1/payees/suggestions/batch';

function todayDMY(): string {
  const [year, month, day] = todayISO().split('-');
  return `${day}/${month}/${year}`;
}

// https://github.com/Rekenraam/rekenraam/issues/64: GET /api/v1/payees stops
// at 2,000 names, so import review and import rules must look payees up on
// the server instead of searching that list.
test('import review and rules find Vendor 2000 beyond the legacy payee list', async ({ page, ownedBookDatabasePath }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Import lookup checking', currencyID);
  seedBulkPayees(ownedBookDatabasePath, 2000);
  const target = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Vendor 2000' });
  const listed = await apiJSON<{ payees: Array<{ id: number }> }>(page, 'GET', '/api/v1/payees');
  expect(listed.payees.map((payee) => payee.id)).not.toContain(target.id);

  // The first lookup is held, then fails: no group may be offered for
  // creation until its name has been checked.
  let releaseFailure!: () => void;
  const failure = new Promise<void>((resolve) => { releaseFailure = resolve; });
  await page.route(`**${batchPath}`, async (route) => {
    await failure;
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  const payeeWrites: string[] = [];
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/v1/payees') payeeWrites.push(request.url());
  });

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'late-vendor.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(
      `Datum;Omschrijving;Bedrag\n${todayDMY()};VENDOR  2000;-1,00\n${todayDMY()};Vendr 2000;-2,00\n${todayDMY()};Fresh corner shop;-3,00\n`
    )
  });
  await page.getByLabel('Mapping name').fill('Late vendor mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  await expect(page.getByText('-3.00')).toBeVisible();

  try {
    await expect(page.getByText('Checking payee names…')).toBeVisible();
    await expect(page.getByRole('button', { name: /^Create “/ })).toHaveCount(0);
  } finally {
    releaseFailure();
  }
  await expect(page.getByText('Payee names could not be checked')).toBeVisible();
  await expect(page.getByRole('button', { name: /^Create “/ })).toHaveCount(0);

  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.getByText('Payee names could not be checked')).toHaveCount(0);
  // The exact name is known: only the near match and the new shop are asked about.
  await expect(page.getByRole('heading', { name: 'Vendr 2000', exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Fresh corner shop', exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'VENDOR  2000', exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Create “VENDOR  2000”' })).toHaveCount(0);

  const near = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Vendr 2000', exact: true }) });
  await near.getByRole('button', { name: target.name, exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Vendr 2000', exact: true })).toHaveCount(0);
  // The resolved group's controls are gone; focus moves to the next group.
  await expect(page.getByRole('heading', { name: 'Fresh corner shop', exact: true })).toBeFocused();

  const fresh = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Fresh corner shop', exact: true }) });
  await fresh.getByLabel('Existing payee').fill('vendor 2000');
  await fresh.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: target.name, exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Fresh corner shop', exact: true })).toHaveCount(0);
  await expect(page.getByText('All payee names in this import are resolved.')).toBeFocused();
  expect(payeeWrites).toEqual([]);

  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  await page.getByRole('button', { name: 'Add rule' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Late vendor rule');
  await page.getByLabel('Contains').fill('vendor');
  // Keyboard choice and clear keep focus on the payee control (PR 112 review).
  const payeeSearch = page.getByLabel('Set payee');
  await payeeSearch.fill('Vendor 2000');
  const result = page.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: target.name, exact: true });
  await result.focus();
  await page.keyboard.press('Enter');
  const clearPayee = page.getByRole('button', { name: 'Clear payee' });
  await expect(clearPayee).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(payeeSearch).toBeFocused();
  await payeeSearch.fill('Vendor 2000');
  await result.click();
  await expect(clearPayee).toBeFocused();
  const saved = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/import-rules' && response.request().method() === 'POST'
  );
  await page.getByRole('button', { name: 'Save rule' }).click();
  expect(await (await saved).json()).toMatchObject({ payee_id: target.id, payee_name: target.name });
  await expect(page.getByText('Import rule saved.')).toBeVisible();
  await expect(page.getByText(`Payee: ${target.name}`)).toBeVisible();

  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const payeeGroup = page.getByRole('group', { name: 'Set payee' });
  await expect(payeeGroup.getByText(target.name, { exact: true })).toBeVisible();
  await expect(payeeGroup.getByRole('button', { name: 'Clear payee' })).toBeVisible();
  // Opening a rule does not move focus to its payee.
  await expect(payeeGroup.getByRole('button', { name: 'Clear payee' })).not.toBeFocused();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();

  // A rename in the payee directory reaches the rules without a reload
  // (PR 112 review).
  const ledgerPages = page.getByRole('navigation', { name: 'Ledger pages' });
  await ledgerPages.getByRole('link', { name: 'Payees' }).click();
  const main = page.getByRole('main');
  await main.getByRole('searchbox', { name: 'Search payees' }).fill('vendor 2000');
  await main.getByRole('button', { name: `Rename ${target.name}` }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Payee name' }).fill('Vendor 2000 renamed');
  await dialog.getByRole('button', { name: 'Save name' }).click();
  await expect(main.getByRole('link', { name: 'Vendor 2000 renamed' })).toBeVisible();
  await ledgerPages.getByRole('link', { name: 'Import' }).click();
  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  await expect(page.getByText('Payee: Vendor 2000 renamed')).toBeVisible();
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.getByRole('group', { name: 'Set payee' }).getByText('Vendor 2000 renamed', { exact: true })).toBeVisible();
});

// PR 112 review: the shell refreshed payee queries after every non-GET
// response, so each lookup answer re-asked every name; and a refetch reports
// success with its last answer, which left Create enabled mid-check.
test('a 101-name statement is checked in two requests, and Create waits for a recheck', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Import batch checking', currencyID);
  const names = Array.from({ length: 101 }, (_, index) => `Batch shop ${String(index).padStart(3, '0')}`);

  const batches: string[][] = [];
  let releaseSecond!: () => void;
  const secondHeld = new Promise<void>((resolve) => { releaseSecond = resolve; });
  let releaseRecheck!: () => void;
  const recheckHeld = new Promise<void>((resolve) => { releaseRecheck = resolve; });
  await page.route(`**${batchPath}`, async (route) => {
    const batch = (route.request().postDataJSON() as { names: string[] }).names;
    batches.push(batch);
    // The second batch answers only after the first has settled, and the
    // recheck after a create is held so the test can look at Create.
    if (batches.length === 2) await secondHeld;
    if (batches.length > 2) await recheckHeld;
    await route.continue();
  });
  const firstAnswered = page.waitForResponse((response) => new URL(response.url()).pathname === batchPath);

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'many-shops.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${names.map((name) => `${todayDMY()};${name};-1,00`).join('\n')}\n`)
  });
  await page.getByLabel('Mapping name').fill('Many shops mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  await firstAnswered;
  releaseSecond();

  const firstCreate = page.getByRole('button', { name: `Create “${names[0]}”` });
  const secondCreate = page.getByRole('button', { name: `Create “${names[1]}”` });
  await expect(page.getByRole('button', { name: `Create “${names[100]}”` })).toBeEnabled();
  await expect(firstCreate).toBeEnabled();
  await expect(page.getByText('Checking payee names…')).toHaveCount(0);
  expect(batches.map((batch) => batch.length)).toEqual([100, 1]);

  await firstCreate.click();
  await expect(page.getByRole('heading', { name: names[0], exact: true })).toHaveCount(0);
  await expect.poll(() => batches.length).toBeGreaterThan(2);
  await expect(page.getByText('Checking payee names…')).toBeVisible();
  await expect(secondCreate).toBeDisabled();
  releaseRecheck();
  await expect(secondCreate).toBeEnabled();
  await expect(page.getByText('Checking payee names…')).toHaveCount(0);
  expect(batches.map((batch) => batch.length)).toEqual([100, 1, 100]);
  expect(batches[2]).not.toContain(names[0]);
});

// PR 112 review: 90 Kelvin signs name the stored "k" x 90 exactly, but commit
// refuses the 270-byte spelling as text, so review must let the owner link
// it. A recheck that fails after the last visible group is resolved keeps its
// status and Retry, and keyboard focus follows each step.
test('an over-long exact spelling is linked, and a failed recheck keeps its status and focus', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Kelvin checking', currencyID);
  const kelvin = '\u212a'.repeat(90);
  const stored = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'k'.repeat(90) });
  const exactShop = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Exact shop' });

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'kelvin.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};${kelvin};-1,00\n${todayDMY()};Exact shop;-2,00\n${todayDMY()};Other shop;-3,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Kelvin mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();

  const long = page.getByRole('region', { name: kelvin, exact: true });
  await expect(long.getByText('This spelling cannot be stored as written', { exact: false })).toBeVisible();
  await expect(long.getByRole('button', { name: /^Create “/ })).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Exact shop', exact: true })).toHaveCount(0);
  await long.getByRole('button', { name: stored.name, exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Other shop', exact: true })).toBeFocused();

  // The create below rechecks Exact shop; that recheck fails once.
  await page.route(`**${batchPath}`, async (route) => {
    const names = (route.request().postDataJSON() as { names: string[] }).names;
    if (!names.includes('Exact shop')) return route.fallback();
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  await page.getByRole('button', { name: 'Create “Other shop”' }).focus();
  await page.keyboard.press('Enter');
  const retry = page.getByRole('button', { name: 'Retry', exact: true });
  await expect(retry).toBeFocused();
  await expect(page.getByText('Payee names could not be checked')).toBeVisible();
  await expect(page.getByText('All payee names in this import are resolved.')).toHaveCount(0);

  await page.keyboard.press('Enter');
  const done = page.getByText('All payee names in this import are resolved.');
  await expect(done).toBeVisible();
  await expect(done).toBeFocused();

  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('3 transactions committed')).toBeVisible();
  for (const payee of [stored, exactShop]) {
    const linked = await apiJSON<{ transactions: Array<{ payee_id: number; payee_name: string }> }>(page, 'GET', `/api/v1/transactions?payee_id=${payee.id}`);
    expect(linked.transactions.map((transaction) => [transaction.payee_id, transaction.payee_name])).toEqual([[payee.id, payee.name]]);
  }
});

// PR 112 review, third round: commit checks a spelling as written and the
// payee API checks it collapsed. Internal padding still lets the owner create
// the payee, an internal tab still offers the exact payee, and a cached
// suggestion is not clickable while its recheck has failed.
test('padded and tabbed spellings resolve, and stale or unchecked choices cannot link an archived payee', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Padded checking', currencyID);
  const zebra = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Zebra Market' });
  const padded = `New padded${' '.repeat(205)}shop`;

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'padded.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};${padded};-1,00\n${todayDMY()};"Zebra\tMarket";-2,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Padded mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();

  const zebraGroup = page.getByRole('region', { name: 'Zebra\tMarket' });
  await expect(zebraGroup.getByText('This spelling cannot be stored as written', { exact: false })).toBeVisible();
  const cached = zebraGroup.getByRole('button', { name: zebra.name, exact: true });
  await expect(cached).toBeEnabled();
  // A current exact answer offers the link, not a Create that would conflict.
  await expect(zebraGroup.getByRole('button', { name: /^Create “/ })).toHaveCount(0);

  // Search finds the payee; it is then archived behind the review's back, so
  // the shown result is stale. The recheck the stale pick starts fails once.
  const search = zebraGroup.getByLabel('Existing payee');
  await search.fill('zebra market');
  const staleResult = zebraGroup.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: zebra.name, exact: true });
  await expect(staleResult).toBeVisible();
  await apiJSON(page, 'POST', `/api/v1/payees/${zebra.id}/archive`, csrfToken, {});
  await page.route(`**${batchPath}`, async (route) => {
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  await staleResult.click();
  await expect(zebraGroup.getByRole('alert')).toHaveText('“Zebra Market” is no longer an active payee. Choose another.');
  await expect(search).toBeFocused();
  await expect(page.getByText('Payee names could not be checked')).toBeVisible();
  await expect(cached).toBeDisabled();
  await expect(search).toBeEnabled();
  await expect(page.getByText('All payee names in this import are resolved.')).toHaveCount(0);

  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(page.getByText('Payee names could not be checked')).toHaveCount(0);
  await expect(cached).toHaveCount(0);

  const paddedGroup = page.getByRole('region', { name: /^New padded/ });
  await expect(paddedGroup.getByText('This spelling cannot be stored as written', { exact: false })).toBeVisible();
  const created = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/payees' && response.request().method() === 'POST'
  );
  await paddedGroup.getByRole('button', { name: 'Create “New padded shop”', exact: true }).click();
  const newPayee = await (await created).json() as { id: number; name: string };
  expect(newPayee.name).toBe('New padded shop');

  await apiJSON(page, 'POST', `/api/v1/payees/${zebra.id}/restore`, csrfToken, {});
  await search.fill('zebra market');
  await zebraGroup.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: zebra.name, exact: true }).click();
  await expect(page.getByText('All payee names in this import are resolved.')).toBeVisible();

  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('2 transactions committed')).toBeVisible();
  for (const payee of [newPayee, zebra]) {
    const linked = await apiJSON<{ transactions: Array<{ payee_id: number; payee_name: string }> }>(page, 'GET', `/api/v1/transactions?payee_id=${payee.id}`);
    expect(linked.transactions.map((transaction) => [transaction.payee_id, transaction.payee_name])).toEqual([[payee.id, payee.name]]);
  }
});

// PR 112 review, fourth round: the group's first spelling (270 bytes of
// Kelvin signs) cannot be a payee name, but the second row's "k" x 90 can, so
// the group creates the payee under that spelling and both rows link to it.
test('a group creates its payee under the first spelling the payee API accepts', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Mixed spelling checking', currencyID);
  const kelvin = 'K'.repeat(90);
  const plain = 'k'.repeat(90);

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'mixed.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};${kelvin};-1,00\n${todayDMY()};${plain};-2,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Mixed spelling mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();

  const group = page.getByRole('region', { name: kelvin, exact: true });
  await expect(group.getByText('Matching rows: 2')).toBeVisible();
  const created = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/payees' && response.request().method() === 'POST'
  );
  await group.getByRole('button', { name: `Create “${plain}”`, exact: true }).click();
  const payee = await (await created).json() as { id: number; name: string };
  expect(payee.name).toBe(plain);
  await expect(page.getByText('All payee names in this import are resolved.')).toBeVisible();

  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('2 transactions committed')).toBeVisible();
  const linked = await apiJSON<{ transactions: Array<{ payee_id: number; payee_name: string }> }>(page, 'GET', `/api/v1/transactions?payee_id=${payee.id}`);
  expect(linked.transactions.map((transaction) => [transaction.payee_id, transaction.payee_name])).toEqual([[payee.id, plain], [payee.id, plain]]);
});

// PR 112 review, fifth round: a chosen payee is read again before it is
// linked. A failed read returns focus to the group's search; while a read is
// pending the controls and Commit wait, even when an earlier choice's refresh
// lands meanwhile; and the row commits with the latest choice.
test('a payee choice being checked holds the controls and Commit, and the latest choice commits', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Choice checking', currencyID);
  const create = (name: string) => apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name });
  const zebra = await create('Zebra Market');
  const harbor = await create('Harbor Shop');
  const south = await create('South Shop');

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'choices.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Zebra Markt;-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Choice mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const group = page.getByRole('region', { name: 'Zebra Markt', exact: true });
  const suggestion = group.getByRole('button', { name: zebra.name, exact: true });
  await expect(suggestion).toBeEnabled();
  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  const commit = page.getByRole('button', { name: 'Commit to ledger' });
  await expect(commit).toBeEnabled();

  // A failed read keeps the group and returns focus to its search.
  await page.route(`**/api/v1/payees/${zebra.id}`, (route) =>
    route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } }), { times: 1 });
  const search = group.getByLabel('Existing payee');
  await suggestion.focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#import-payee-error')).toBeVisible();
  await expect(search).toBeFocused();

  // A stale pick of an archived payee starts a refresh, which is held.
  await search.fill('south shop');
  const results = group.getByRole('list', { name: 'Matching payees' });
  await expect(results.getByRole('button', { name: south.name, exact: true })).toBeVisible();
  await apiJSON(page, 'POST', `/api/v1/payees/${south.id}/archive`, csrfToken, {});
  let releaseRefresh!: () => void;
  const refreshHeld = new Promise<void>((resolve) => { releaseRefresh = resolve; });
  await page.route(`**${batchPath}`, async (route) => { await refreshHeld; await route.continue(); });
  await results.getByRole('button', { name: south.name, exact: true }).click();
  await expect(group.getByRole('alert')).toHaveText('“South Shop” is no longer an active payee. Choose another.');

  // The next choice is held while it is read; the earlier refresh landing
  // meanwhile must not release the controls or Commit.
  let releaseHarbor!: () => void;
  const harborHeld = new Promise<void>((resolve) => { releaseHarbor = resolve; });
  await page.route(`**/api/v1/payees/${harbor.id}`, async (route) => { await harborHeld; await route.continue(); }, { times: 1 });
  await search.fill('harbor shop');
  await results.getByRole('button', { name: harbor.name, exact: true }).click();
  await expect(search).toBeDisabled();
  await expect(commit).toBeDisabled();
  releaseRefresh();
  await expect(page.getByText('Checking payee names…')).toHaveCount(0);
  await expect(search).toBeDisabled();
  await expect(commit).toBeDisabled();

  releaseHarbor();
  await expect(page.getByText('All payee names in this import are resolved.')).toBeVisible();
  await expect(commit).toBeEnabled();
  await commit.click();
  await expect(page.getByText('1 transactions committed')).toBeVisible();
  const linked = await apiJSON<{ transactions: Array<{ payee_id: number; payee_name: string }> }>(page, 'GET', `/api/v1/transactions?payee_id=${harbor.id}`);
  expect(linked.transactions.map((transaction) => [transaction.payee_id, transaction.payee_name])).toEqual([[harbor.id, harbor.name]]);
});

// PR 112 review, sixth round: a check started before the batch was closed
// and reopened must not overwrite the choice made in the reopened review.
test('a payee check from before the batch was reopened cannot overwrite the new choice', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Reopen checking', currencyID);
  const create = (name: string) => apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name });
  const harbor = await create('Harbor Shop');
  const south = await create('South Shop');

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'reopen.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Corner place;-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Reopen mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const group = page.getByRole('region', { name: 'Corner place', exact: true });
  const search = group.getByLabel('Existing payee');
  const results = group.getByRole('list', { name: 'Matching payees' });

  let releaseHarbor!: () => void;
  const harborHeld = new Promise<void>((resolve) => { releaseHarbor = resolve; });
  await page.route(`**/api/v1/payees/${harbor.id}`, async (route) => { await harborHeld; await route.continue(); }, { times: 1 });
  await search.fill('harbor shop');
  await results.getByRole('button', { name: harbor.name, exact: true }).click();
  await expect(search).toBeDisabled();

  await page.getByRole('navigation', { name: 'Ledger pages' }).getByRole('link', { name: 'Import' }).click();
  await expect(group).toHaveCount(0);
  await page.goBack();
  await expect(search).toBeEnabled();
  await search.fill('south shop');
  await results.getByRole('button', { name: south.name, exact: true }).click();
  await expect(page.getByText('All payee names in this import are resolved.')).toBeVisible();

  const staleAnswer = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v1/payees/${harbor.id}`);
  releaseHarbor();
  await staleAnswer;

  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('1 transactions committed')).toBeVisible();
  for (const [payee, count] of [[south, 1], [harbor, 0]] as const) {
    const linked = await apiJSON<{ transactions: unknown[] }>(page, 'GET', `/api/v1/transactions?payee_id=${payee.id}`);
    expect(linked.transactions, payee.name).toHaveLength(count);
  }
});

// PR 112 review, sixth round: groups can move while a choice is checked, so
// a failed check returns focus to its own group, found by name.
test('a failed payee check returns focus to its own group after another group is inserted above', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Focus order checking', currencyID);
  const zebra = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Zebra Market' });

  // The first lookup drops Alpha shop's answer, so only Zebra Markt shows.
  await page.route(`**${batchPath}`, async (route) => {
    const response = await route.fetch();
    const body = await response.json() as { results: Array<{ name: string }> };
    await route.fulfill({ response, json: { results: body.results.filter((result) => result.name !== 'Alpha shop') } });
  }, { times: 1 });

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'order.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Alpha shop;-1,00\n${todayDMY()};Zebra Markt;-2,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Order mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const zebraGroup = page.getByRole('region', { name: 'Zebra Markt', exact: true });
  const alphaHeading = page.getByRole('heading', { name: 'Alpha shop', exact: true });
  await expect(zebraGroup).toBeVisible();
  await expect(alphaHeading).toHaveCount(0);

  // Zebra Markt's check is held; meanwhile a Retry inserts Alpha shop above
  // it; then the check fails.
  let releaseCheck!: () => void;
  const checkHeld = new Promise<void>((resolve) => { releaseCheck = resolve; });
  await page.route(`**/api/v1/payees/${zebra.id}`, async (route) => {
    await checkHeld;
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  await zebraGroup.getByRole('button', { name: zebra.name, exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(zebraGroup.getByLabel('Existing payee')).toBeDisabled();

  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(alphaHeading).toBeVisible();
  await expect(page.getByRole('heading', { level: 3 }).first()).toHaveText('Alpha shop');
  releaseCheck();
  await expect(page.locator('#import-payee-error')).toBeVisible();
  await expect(zebraGroup.getByLabel('Existing payee')).toBeFocused();
});

// PR 112 review, seventh round: a create whose answer arrives after its batch
// was closed and reopened has still written the payee, so the reopened review
// must stop offering Create (which would get 409) and offer the payee instead.
test('a payee created before the batch was reopened is offered, not created again', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Late create checking', currencyID);
  const padded = `New padded${' '.repeat(205)}shop`;

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'late-create.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};${padded};-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Late create mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const group = page.getByRole('region', { name: /^New padded/ });
  const createButton = group.getByRole('button', { name: 'Create “New padded shop”', exact: true });
  await expect(createButton).toBeEnabled();

  // The server saves the payee; its 201 reaches the page only after the
  // batch was left and reopened.
  let releaseCreated!: () => void;
  const createdHeld = new Promise<void>((resolve) => { releaseCreated = resolve; });
  let saved!: () => void;
  const serverSaved = new Promise<void>((resolve) => { saved = resolve; });
  await page.route('**/api/v1/payees', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const response = await route.fetch();
    saved();
    await createdHeld;
    await route.fulfill({ response });
  }, { times: 1 });
  await createButton.click();
  await serverSaved;

  await page.getByRole('navigation', { name: 'Ledger pages' }).getByRole('link', { name: 'Import' }).click();
  await expect(group).toHaveCount(0);
  await page.goBack();
  await expect(group).toBeVisible();

  const answered = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/payees' && response.request().method() === 'POST'
  );
  releaseCreated();
  const created = await (await answered).json() as { id: number; name: string };
  await expect(createButton).toHaveCount(0);
  await group.getByRole('button', { name: created.name, exact: true }).click();
  await expect(page.getByText('All payee names in this import are resolved.')).toBeVisible();
});

// PR 112 review, eighth round: a failed Create refreshes the lookups, which
// disables Create until they land, so focus goes to the group's search field.
test('a failed Create returns focus to the group search while the lookups refresh', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Failed create checking', currencyID);

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'failed-create.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Brand new place;-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Failed create mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const group = page.getByRole('region', { name: 'Brand new place', exact: true });
  const createButton = group.getByRole('button', { name: 'Create “Brand new place”', exact: true });
  await expect(createButton).toBeEnabled();

  await page.route('**/api/v1/payees', (route) => route.request().method() === 'POST'
    ? route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } })
    : route.fallback(), { times: 1 });
  let releaseRefresh!: () => void;
  const refreshHeld = new Promise<void>((resolve) => { releaseRefresh = resolve; });
  await page.route(`**${batchPath}`, async (route) => { await refreshHeld; await route.continue(); }, { times: 1 });

  await createButton.focus();
  await page.keyboard.press('Enter');
  await expect(page.locator('#import-payee-error')).toBeVisible();
  const search = group.getByLabel('Existing payee');
  await expect(createButton).toBeDisabled();
  await expect(search).toBeFocused();
  releaseRefresh();
  await expect(createButton).toBeEnabled();
  await expect(search).toBeFocused();
});

// PR 112 review, ninth round: a failed Create's refresh can find the payee
// (409, or a lost response after the server saved it) and remove the group
// that held focus. Focus moves to the panel's status line, which stays.
test('a group resolved by a refresh after a failed Create hands focus to the next group or the status line', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Recovery checking', currencyID);

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'recovery.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Conflict place;-1,00\n${todayDMY()};Lost answer place;-2,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Recovery mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const conflictGroup = page.getByRole('region', { name: 'Conflict place', exact: true });
  const lostGroup = page.getByRole('region', { name: 'Lost answer place', exact: true });
  await expect(conflictGroup.getByRole('button', { name: 'Create “Conflict place”' })).toBeEnabled();
  const status = page.locator('#import-payees-status');

  // Someone else creates the payee first: Create gets 409.
  const conflict = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Conflict place' });
  await conflictGroup.getByRole('button', { name: 'Create “Conflict place”' }).focus();
  await page.keyboard.press('Enter');
  await expect(conflictGroup).toHaveCount(0);
  // Another group still waits, so focus goes to it, not the blank status line.
  await expect(lostGroup.getByRole('heading', { name: 'Lost answer place', exact: true })).toBeFocused();

  // The server saves the next payee, but its answer is lost.
  await page.route('**/api/v1/payees', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    await route.fetch();
    await route.abort('connectionreset');
  }, { times: 1 });
  await lostGroup.getByRole('button', { name: 'Create “Lost answer place”' }).focus();
  await page.keyboard.press('Enter');
  await expect(lostGroup).toHaveCount(0);
  await expect(status).toHaveText('All payee names in this import are resolved.');
  await expect(status).toBeFocused();

  await page.getByLabel('Target account', { exact: true }).selectOption(String(account.id));
  await page.getByLabel('Currency', { exact: true }).selectOption(String(currencyID));
  await page.getByLabel('Default category').selectOption({ index: 1 });
  await page.getByRole('button', { name: 'Apply to all rows' }).click();
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('2 transactions committed')).toBeVisible();
  const lost = (await apiJSON<{ payees: Array<{ id: number; name: string }> }>(page, 'GET', '/api/v1/payees?q=Lost%20answer%20place')).payees
    .find((payee) => payee.name === 'Lost answer place');
  expect(lost).toBeDefined();
  for (const payee of [conflict, lost!]) {
    const linked = await apiJSON<{ transactions: Array<{ payee_id: number }> }>(page, 'GET', `/api/v1/transactions?payee_id=${payee.id}`);
    expect(linked.transactions.map((transaction) => transaction.payee_id), payee.name).toEqual([payee.id]);
  }
});

// PR 112 review, eleventh round: one refresh can remove the focused group and
// the one before it; focus goes to the nearest group still shown.
test('a refresh that removes the focused group and its predecessor focuses the nearest remaining group', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Nearest group checking', currencyID);

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'nearest.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};First waiting place;-1,00\n${todayDMY()};Second taken place;-2,00\n${todayDMY()};Third taken place;-3,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Nearest mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const third = page.getByRole('region', { name: 'Third taken place', exact: true });
  await expect(third.getByRole('button', { name: 'Create “Third taken place”' })).toBeEnabled();

  // Both later names are created elsewhere; Create on the third gets 409,
  // and the refresh that follows removes the second and third groups at once.
  for (const name of ['Second taken place', 'Third taken place']) {
    await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name });
  }
  await third.getByRole('button', { name: 'Create “Third taken place”' }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('region', { name: 'Second taken place', exact: true })).toHaveCount(0);
  await expect(third).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'First waiting place', exact: true })).toBeFocused();
});

// PR 112 review, twelfth round: a Retry that succeeds with a name still to
// review blanks the status line that held focus; focus moves to that group.
test('a successful Retry moves focus from the status line to the group it brings', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  await createCashAccount(page, csrfToken, 'Retry focus checking', currencyID);

  await page.route(`**${batchPath}`, (route) =>
    route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } }), { times: 1 });
  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'retry-focus.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Retry review place;-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Retry focus mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const retry = page.getByRole('button', { name: 'Retry', exact: true });
  await retry.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'Retry review place', exact: true })).toBeFocused();
  await expect(page.locator('#import-payees-status')).toHaveText('');
});

// Import review ranks a name's suggestions by use, as the editor does
// (https://github.com/Rekenraam/rekenraam/issues/182). A transaction saved
// while the review is open changes that use, so the review asks again
// (#182 review, round 3).
test('a transaction saved during import review reorders its payee suggestions', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Ranked import checking', currencyID);
  const category = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Ranked import expense', category_type: 'expense'
  });
  const today = await ownerToday(page);
  for (const name of ['Albert Heijn', 'Alpine Shop']) {
    const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name });
    await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: today,
      payee_id: payee.id,
      journal_entries: [{
        entry_date: today,
        postings: [
          { account_id: account.id, quantity_value: '-450', quantity_scale: 2, commodity_id: currencyID },
          { account_id: category.id, quantity_value: '450', quantity_scale: 2, commodity_id: currencyID }
        ]
      }]
    });
  }

  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'ranked-names.csv',
    mimeType: 'text/csv',
    buffer: Buffer.from(`Datum;Omschrijving;Bedrag\n${todayDMY()};Al;-1,00\n`)
  });
  await page.getByLabel('Mapping name').fill('Ranked names mapping');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  const group = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Al', exact: true }) });
  const suggested = group.getByRole('button', { name: /^(Albert Heijn|Alpine Shop)$/ });
  // Equal use: the names decide.
  await expect(suggested).toHaveText(['Albert Heijn', 'Alpine Shop']);

  // A second use puts Alpine Shop first.
  await page.locator('#main-content').focus();
  await page.keyboard.press('n');
  const entry = page.getByRole('dialog', { name: 'New transaction', exact: true });
  await entry.getByRole('combobox', { name: 'Account', exact: true }).selectOption({ label: account.name });
  await entry.getByLabel('Amount', { exact: true }).fill('4.50');
  await entry.getByRole('combobox', { name: 'Category', exact: true }).fill(category.name);
  await entry.getByRole('listbox', { name: 'Category', exact: true }).getByText(category.name, { exact: true }).click();
  await entry.getByRole('combobox', { name: 'Payee', exact: true }).fill('Alpine Shop');
  await entry.getByRole('option', { name: 'Alpine Shop', exact: true }).click();
  const saved = page.waitForResponse((response) =>
    new URL(response.url()).pathname === '/api/v1/transactions' && response.request().method() === 'POST'
  );
  await entry.getByRole('button', { name: 'Save transaction', exact: true }).click();
  expect((await saved).status()).toBe(201);
  await expect(entry).toHaveCount(0);

  await expect(suggested).toHaveText(['Alpine Shop', 'Albert Heijn']);
});
