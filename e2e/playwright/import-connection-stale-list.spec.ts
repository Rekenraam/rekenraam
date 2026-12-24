import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';
import { requireTrading212Stub, setTrading212Fills, setTrading212Outage } from './support/trading212';

/**
 * https://github.com/Rekenraam/rekenraam/issues/153: the auto-refresh toggle
 * and the cash-account picker change one setting. A list read before another
 * tab renamed the connection must not write the old name or config back.
 */

requireTrading212Stub();

type Connection = {
  id: number; display_name: string; config: string; auto_refresh_enabled: boolean; cash_account_id?: number;
};

async function openConnection(page: Page, label: string) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const name = `${label} ${Date.now()}`;
  const first = await createCashAccount(page, csrfToken, `${name} first`, currencyID);
  const second = await createCashAccount(page, csrfToken, `${name} second`, currencyID);
  const third = await createCashAccount(page, csrfToken, `${name} third`, currencyID);
  const apiKey = `e2e-${name}`;
  await setTrading212Fills(apiKey, { ticker: 'STALE', isin: '', currency: 'EUR' }, []);
  const connection = await apiJSON<Connection>(page, 'POST', '/api/v1/import-connections', csrfToken, {
    source: 'trading212', display_name: name, api_key: apiKey, cash_account_id: first.id
  });
  await page.goto('/app/ledger/import?view=connections');
  const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name, exact: true }) });
  await expect(row).toBeVisible();
  const stored = async () => (await apiJSON<{ connections: Connection[] }>(page, 'GET', '/api/v1/import-connections'))
    .connections.find(candidate => candidate.id === connection.id)!;
  return { csrfToken, name, first, second, third, connection, row, stored };
}

/** Lists a second connection beside the one `openConnection` made. */
async function openOtherConnection(page: Page, csrfToken: string, name: string) {
  const other = `Other ${name}`;
  await setTrading212Fills(`e2e-${other}`, { ticker: 'STALE', isin: '', currency: 'EUR' }, []);
  await apiJSON(page, 'POST', '/api/v1/import-connections', csrfToken, {
    source: 'trading212', display_name: other, api_key: `e2e-${other}`
  });
  await page.reload();
  const otherRow = page.getByRole('row').filter({ has: page.getByRole('cell', { name: other, exact: true }) });
  await expect(otherRow).toBeVisible();
  return { otherRow };
}

/** Holds the list reads that start from now on; returns their count and a release. */
async function holdConnectionList(page: Page) {
  let answer!: () => void;
  const answered = new Promise<void>(resolve => { answer = resolve; });
  const held = { reads: 0, release: () => answer() };
  await page.route('**/api/v1/import-connections', async route => {
    if (route.request().method() !== 'GET') return route.continue();
    held.reads++;
    const response = await route.fetch();
    await answered;
    // A read that a newer one replaced may be gone by now.
    await route.fulfill({ response }).catch(() => undefined);
  });
  return held;
}

/** Deletes from the row: the first button asks, and the confirming one has the same name. */
async function deleteConnection(row: Locator) {
  await row.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(row).toContainText('Delete this connection?');
  await row.getByRole('button', { name: 'Delete', exact: true }).click();
}

async function addConnection(page: Page, name: string) {
  await page.getByRole('button', { name: 'Add connection', exact: true }).click();
  await page.getByLabel('Display name', { exact: true }).fill(name);
  await page.getByLabel('API key', { exact: true }).fill(`e2e-${name}`);
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
}

for (const action of ['toggle', 'cash account'] as const) {
  test(`a ${action} change from an old list keeps a newer name and config`, async ({ page }) => {
    const { csrfToken, name, first, second, connection, row, stored } = await openConnection(page, `Stale ${action}`);
    const renamed = `Renamed elsewhere ${name}`;
    const config = '{"label":"newer"}';
    await apiJSON(page, 'PATCH', `/api/v1/import-connections/${connection.id}`, csrfToken, { display_name: renamed, config });

    if (action === 'toggle') await row.getByRole('switch').click();
    else await row.getByRole('combobox').selectOption(String(second.id));

    // The screen re-reads the list after its save, which shows the new name.
    await expect(page.getByRole('cell', { name: renamed, exact: true })).toBeVisible();
    expect(await stored()).toMatchObject({
      display_name: renamed, config,
      auto_refresh_enabled: action === 'toggle',
      cash_account_id: action === 'toggle' ? first.id : second.id
    });
  });
}

test('a cash account that could not be saved is not left selected', async ({ page }) => {
  const { first, second, connection, row, stored } = await openConnection(page, 'Failed cash account');
  await page.route(`**/api/v1/import-connections/${connection.id}`, route =>
    route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } } }));
  const picker = row.getByRole('combobox');
  await expect(picker).toHaveValue(String(first.id));

  await picker.selectOption(String(second.id));

  await expect(page.getByText('Could not set the cash account.')).toBeVisible();
  await expect(picker).toHaveValue(String(first.id));
  expect((await stored()).cash_account_id).toBe(first.id);
});

// A failed reply does not say what is stored: the save may have landed, or
// another tab may have saved since this list was read. The screen re-reads.
test('a saved change whose reply was lost shows what was stored, without an error', async ({ page }) => {
  const { second, connection, row, stored } = await openConnection(page, 'Lost reply');
  await page.route(`**/api/v1/import-connections/${connection.id}`, async route => {
    await route.fetch();
    await new Promise(resolve => setTimeout(resolve, 500));
    await route.abort();
  });

  await row.getByRole('combobox').selectOption(String(second.id));
  // Locked until the list was read again, so the outcome is known by then.
  await expect(row.getByRole('combobox')).toBeDisabled();
  await expect(row.getByRole('combobox')).toBeEnabled();
  await expect(row.getByRole('combobox')).toHaveValue(String(second.id));
  await expect(page.getByText('Could not set the cash account.')).toHaveCount(0);

  await row.getByRole('switch').click();
  await expect(row.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
  await expect(row.getByRole('switch')).toBeEnabled();
  await expect(page.getByText('Could not change auto-refresh.')).toHaveCount(0);
  expect(await stored()).toMatchObject({ cash_account_id: second.id, auto_refresh_enabled: true });
});

test('a failed cash account change shows the account another tab saved', async ({ page }) => {
  const { csrfToken, second, third, connection, row } = await openConnection(page, 'Other tab');
  await apiJSON(page, 'PATCH', `/api/v1/import-connections/${connection.id}`, csrfToken, { cash_account_id: third.id });
  await page.route(`**/api/v1/import-connections/${connection.id}`, route =>
    route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } } }));

  await row.getByRole('combobox').selectOption(String(second.id));

  await expect(page.getByText('Could not set the cash account.')).toBeVisible();
  await expect(row.getByRole('combobox')).toHaveValue(String(third.id));
});

test('an unreachable server keeps the connections last read, and says so', async ({ page }) => {
  const { first, second, row } = await openConnection(page, 'Unreachable');
  const picker = row.getByRole('combobox');
  const toggle = row.getByRole('switch');
  const loadError = page.getByText('Could not load the connections.');
  const unavailable = /\/api\/v1\/import-connections(\/\d+)?$/;
  await page.route(unavailable, route =>
    route.fulfill({ status: 502, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } } }));

  await picker.selectOption(String(second.id));
  await expect(page.getByText('Could not set the cash account.')).toBeVisible();
  await expect(loadError).toBeVisible();
  await expect(picker).toBeEnabled();
  await expect(picker).toHaveValue(String(first.id));

  await toggle.click();
  await expect(page.getByText('Could not change auto-refresh.')).toBeVisible();
  await expect(toggle).toBeEnabled();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');

  // Trying again once the server answers saves and clears the load error.
  await page.unroute(unavailable);
  await picker.selectOption(String(second.id));
  await expect(loadError).toHaveCount(0);
  await expect(picker).toHaveValue(String(second.id));
});

test('a deleted connection whose reply was lost leaves the list without an error', async ({ page }) => {
  const { connection, row, stored } = await openConnection(page, 'Lost delete');
  await page.route(`**/api/v1/import-connections/${connection.id}`, async route => {
    await route.fetch();
    await route.abort();
  });

  await deleteConnection(row);

  await expect(row).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Add connection', exact: true })).toBeVisible();
  await expect(page.getByText('Could not delete the connection.')).toHaveCount(0);
  expect(await stored()).toBeUndefined();
});

test('a connection that could not be deleted stays listed with the error', async ({ page }) => {
  const { connection, row, stored } = await openConnection(page, 'Failed delete');
  await page.route(`**/api/v1/import-connections/${connection.id}`, route =>
    route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } } }));

  await deleteConnection(row);

  await expect(page.getByText('Could not delete the connection.')).toBeVisible();
  await expect(row).toBeVisible();
  expect(await stored()).toBeDefined();
});

test('an added connection whose reply was lost is listed, and the form says it may have been saved', async ({ page }) => {
  await openConnection(page, 'Lost add');
  const name = `Added ${Date.now()}`;
  await setTrading212Fills(`e2e-${name}`, { ticker: 'STALE', isin: '', currency: 'EUR' }, []);
  await page.route('**/api/v1/import-connections', async route => {
    if (route.request().method() !== 'POST') return route.continue();
    await route.fetch();
    await route.abort();
  });

  await addConnection(page, name);

  await expect(page.getByRole('cell', { name, exact: true })).toBeVisible();
  await expect(page.getByText('The connection may have been saved. Check the list before you save it again.')).toBeVisible();
  await expect(page.getByText('Could not save the connection.')).toHaveCount(0);

  // The server refuses the second save, so nothing is stored twice.
  await page.unroute('**/api/v1/import-connections');
  await page.getByRole('button', { name: 'Save connection', exact: true }).click();
  await expect(page.getByText('A connection with this name already exists.')).toBeVisible();
  await expect(page.getByRole('cell', { name, exact: true })).toHaveCount(1);
});

// The shared counts can answer long after the list. By then the owner may be
// busy with something else on this page, which a late reset must not touch.
async function holdReviewCount(page: Page) {
  let answer!: () => void;
  const answered = new Promise<void>(resolve => { answer = resolve; });
  await page.route('**/api/v1/attention', async route => { await answered; await route.continue(); });
  return async () => {
    const count = page.waitForResponse('**/api/v1/attention');
    answer();
    await (await count).finished();
    // Whatever waited for the count has run by now.
    await page.evaluate(() => new Promise(resolve => setTimeout(resolve, 250)));
  };
}

test('a slow Review count does not close the next delete question', async ({ page }) => {
  const { csrfToken, name, row } = await openConnection(page, 'Slow delete');
  const { otherRow } = await openOtherConnection(page, csrfToken, name);
  const releaseCount = await holdReviewCount(page);

  await deleteConnection(row);
  await expect(row).toHaveCount(0);
  await otherRow.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(otherRow).toContainText('Delete this connection?');
  await releaseCount();

  await expect(otherRow).toContainText('Delete this connection?');
});

test('a slow Review count does not hold the add form open', async ({ page }) => {
  await openConnection(page, 'Slow add');
  const name = `Added ${Date.now()}`;
  await setTrading212Fills(`e2e-${name}`, { ticker: 'STALE', isin: '', currency: 'EUR' }, []);
  await holdReviewCount(page);

  await addConnection(page, name);

  await expect(page.getByRole('cell', { name, exact: true })).toBeVisible();
  await expect(page.getByLabel('Display name', { exact: true })).toHaveCount(0);
});

test('the add form keeps the entry being saved until the save ends', async ({ page }) => {
  await openConnection(page, 'Held add');
  const name = `Held ${Date.now()}`;
  await setTrading212Fills(`e2e-${name}`, { ticker: 'STALE', isin: '', currency: 'EUR' }, []);
  let release!: () => void;
  const released = new Promise<void>(resolve => { release = resolve; });
  await page.route('**/api/v1/import-connections', async route => {
    if (route.request().method() === 'POST') await released;
    await route.continue();
  });

  await addConnection(page, name);

  // Cancel would not stop the save, and a second entry typed here would be lost.
  await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeDisabled();
  await expect(page.getByLabel('Display name', { exact: true })).toBeDisabled();
  await expect(page.getByLabel('API key', { exact: true })).toBeDisabled();
  // Hiding the form would also hide a failed save.
  await expect(page.getByRole('button', { name: 'Add connection', exact: true })).toBeDisabled();
  release();
  await expect(page.getByRole('cell', { name, exact: true })).toBeVisible();
  await expect(page.getByLabel('Display name', { exact: true })).toHaveCount(0);
});

test('a provider outage says that nothing was saved', async ({ page }) => {
  await openConnection(page, 'Outage');
  const name = `Outage add ${Date.now()}`;
  await setTrading212Outage(`e2e-${name}`);

  await addConnection(page, name);

  await expect(page.getByText('Trading 212 did not answer as expected, so the key could not be checked. Nothing was saved. Try again later.')).toBeVisible();
  await expect(page.getByText('may have been saved', { exact: false })).toHaveCount(0);
  await expect(page.getByRole('cell', { name, exact: true })).toHaveCount(0);
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue(name);
});

test('a delete whose reply was lost shows no error when another change refreshes the list', async ({ page }) => {
  const { csrfToken, name, connection, row } = await openConnection(page, 'Overlap');
  const { otherRow } = await openOtherConnection(page, csrfToken, name);
  await page.route(`**/api/v1/import-connections/${connection.id}`, async route => {
    await route.fetch();
    await route.abort();
  });
  const list = await holdConnectionList(page);

  await deleteConnection(row);
  await expect.poll(() => list.reads).toBe(1);
  await otherRow.getByRole('switch').click();
  await expect.poll(() => list.reads).toBe(2);
  list.release();

  await expect(row).toHaveCount(0);
  await expect(otherRow.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
  await expect(otherRow.getByRole('switch')).toBeEnabled();
  await expect(page.getByText('Could not delete the connection.')).toHaveCount(0);
});

test('a switch stays locked until its own change is shown', async ({ page }) => {
  const { csrfToken, name, row } = await openConnection(page, 'Two switches');
  const { otherRow } = await openOtherConnection(page, csrfToken, name);
  const list = await holdConnectionList(page);

  await row.getByRole('switch').click();
  await expect.poll(() => list.reads).toBe(1);
  await otherRow.getByRole('switch').click();
  await expect.poll(() => list.reads).toBe(2);

  await expect(row.getByRole('switch')).toBeDisabled();
  await expect(otherRow.getByRole('switch')).toBeDisabled();
  list.release();
  for (const each of [row, otherRow]) {
    await expect(each.getByRole('switch')).toBeEnabled();
    await expect(each.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
  }
});
