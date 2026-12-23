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
  return { csrfToken, name, first, second, connection, row, stored };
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
