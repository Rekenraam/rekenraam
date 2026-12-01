import { expect, test } from './support/owned-book';
import { apiJSON } from './support/api';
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

  const fresh = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Fresh corner shop', exact: true }) });
  await fresh.getByLabel('Existing payee').fill('vendor 2000');
  await fresh.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: target.name, exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Resolve payees' })).toBeHidden();
  expect(payeeWrites).toEqual([]);

  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  await page.getByRole('button', { name: 'Add rule' }).click();
  await page.getByLabel('Name', { exact: true }).fill('Late vendor rule');
  await page.getByLabel('Contains').fill('vendor');
  await page.getByLabel('Set payee').fill('Vendor 2000');
  await page.getByRole('list', { name: 'Matching payees' }).getByRole('button', { name: target.name, exact: true }).click();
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
});
