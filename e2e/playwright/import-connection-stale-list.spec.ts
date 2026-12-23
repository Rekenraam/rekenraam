import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';
import { requireTrading212Stub, setTrading212Fills } from './support/trading212';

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
test('a saved change whose reply was lost shows what was stored', async ({ page }) => {
  const { second, connection, row, stored } = await openConnection(page, 'Lost reply');
  await page.route(`**/api/v1/import-connections/${connection.id}`, async route => {
    await route.fetch();
    await route.abort();
  });

  await row.getByRole('combobox').selectOption(String(second.id));
  await expect(page.getByText('Could not set the cash account.')).toBeVisible();
  await expect(row.getByRole('combobox')).toHaveValue(String(second.id));

  await row.getByRole('switch').click();
  await expect(row.getByRole('switch')).toHaveAttribute('aria-checked', 'true');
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

test('a deleted connection whose reply was lost leaves the list', async ({ page }) => {
  const { connection, row, stored } = await openConnection(page, 'Lost delete');
  await page.route(`**/api/v1/import-connections/${connection.id}`, async route => {
    await route.fetch();
    await route.abort();
  });

  await row.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(row).toContainText('Delete this connection?');
  await row.getByRole('button', { name: 'Delete', exact: true }).click();

  await expect(page.getByText('Could not delete the connection.')).toBeVisible();
  await expect(row).toHaveCount(0);
  expect(await stored()).toBeUndefined();
});
