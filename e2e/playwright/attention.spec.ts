import { test, expect } from './support/owned-book';
import { apiJSON } from './support/api';
import { createCashAccount, ensureCurrency, readyForLedger } from './support/ledger';
import { expectNoAccessibilityViolations } from './support/a11y';
import { requireTrading212Stub, revokeTrading212Key, setTrading212Fills } from './support/trading212';

const review = (page: import('@playwright/test').Page) => page.locator('header').getByRole('link', { name: /^Review / });
const run = { last_success_at: null, last_failure_at: null, latest_status: '', running: false };
/** Notes and status of a fresh book, for mocked attention reads. */
const freshExtras = () => ({
  notes: [{ id: 'reconciliation', state: 'ready', count: 0, never_count: 0, out_of_date_after_days: 60, oldest_date: null as string | null }],
  status: {
    state: 'ready', time_zone: 'UTC', backups: { ...run, enabled: true, retention_count: 14, retention_max_age_days: null },
    self_check: { ...run }, refresh: { ...run }, market_sources: [], connections: [], staged_file_batches: 0
  }
});

test('posted non-default currency exposes missing FX in pricing and Review, then recovers with a manual rate', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  // Keep the fixture provider-free even if queued coverage runs during it.
  const { sources } = await apiJSON<{ sources: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/pricing/sources');
  const manual = sources.find(source => source.code === 'manual')!;
  await apiJSON(page, 'PUT', '/api/v1/pricing/policy', csrfToken, {
    default_source_id: manual.id, refresh_enabled: false,
    change_reason: 'Synthetic manual-only coverage fixture'
  });
  const foreignCode = currencyID === (await ensureCurrency(page, csrfToken, 'USD', 'US Dollar')) ? 'EUR' : 'USD';
  const foreign = await ensureCurrency(page, csrfToken, foreignCode, foreignCode);
  const { currencies } = await apiJSON<{ currencies: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/currencies');
  const quoteCode = currencies.find(currency => currency.id === currencyID)!.code;
  const first = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: 'FX receivable', account_class: 'asset', account_kind: 'receivable', allows_postings: true
  });
  const second = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: 'FX payable', account_class: 'liability', account_kind: 'payable', allows_postings: true
  });
  const { owner_today: today } = await apiJSON<{ owner_today: string }>(page, 'GET', '/api/v1/auth/session');
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    status: 'posted', transaction_date: today, journal_entries: [{ postings: [
      { account_id: first.id, commodity_id: foreign, quantity_value: '10000', quantity_scale: 2 },
      { account_id: second.id, commodity_id: foreign, quantity_value: '-10000', quantity_scale: 2 }
    ] }]
  });
  await page.goto('/app/investments/prices');
  const pair = page.locator('li').filter({ has: page.getByRole('button', { name: `${foreignCode} in ${quoteCode}`, exact: true }) });
  await expect(pair).toContainText('No usable observation');
  await review(page).click();
  const needsAction = page.getByRole('list', { name: 'Needs action', exact: true });
  // A lone missing value is named, as Home names it.
  const rates = needsAction.getByRole('link', { name: `Exchange rate missing for ${foreignCode}`, exact: true });
  await expect(rates).toHaveAttribute('href', '/app/settings/currencies');
  await expect(needsAction.locator('li').filter({ has: page.getByRole('link', { name: `Exchange rate missing for ${foreignCode}`, exact: true }) })).toContainText('Totals that need them are not shown');
  await apiJSON(page, 'POST', '/api/v1/pricing/manual', csrfToken, {
    base_commodity_id: foreign, quote_commodity_id: currencyID, valuation_date: today,
    price_value: '125', price_scale: 2, base_quantity_value: '1', base_quantity_scale: 0,
    reason: 'Synthetic FX coverage recovery'
  });
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  await expect(rates).toHaveCount(0);
  await page.goto('/app/investments/prices');
  await expect(pair).toContainText('Within age limit');
});

test('real draft count reaches header, Home and tab, and updates after discard', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const first = await createCashAccount(page, csrfToken, 'Attention cash', currencyID);
  const second = await createCashAccount(page, csrfToken, 'Attention savings', currencyID);
  const session = await apiJSON<{ owner_today: string }>(page, 'GET', '/api/v1/auth/session');
  const template = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/recurring/templates', csrfToken, {
    name: 'Attention transfer', frequency: 'daily', starts_on: session.owner_today, lead_days: 0,
    postings: [
      { account_id: first.id, commodity_id: currencyID, quantity_value: '-100', quantity_scale: 2 },
      { account_id: second.id, commodity_id: currencyID, quantity_value: '100', quantity_scale: 2 }
    ]
  });
  await apiJSON(page, 'POST', `/api/v1/recurring/templates/${template.id}/run-now`, csrfToken, {});
  await page.goto('/app');
  const attention = await apiJSON<{ total_known: number }>(page, 'GET', '/api/v1/attention');
  expect(attention.total_known).toBe(1);
  await expect(review(page)).toContainText('1');
  await expect(review(page)).toHaveAccessibleDescription('Items to review: 1');
  await expect(page.getByTestId('home-status').getByRole('link', { name: /1 draft to review/ })).toHaveAttribute('href', '/app/review');
  await review(page).click();
  await expect(page).toHaveURL('/app/review');
  await page.getByRole('list', { name: 'Needs action', exact: true }).getByRole('link', { name: '1 draft', exact: true }).click();
  await expect(page).toHaveURL('/app/planning/recurring');
  await page.goBack();
  await expect(page).toHaveURL('/app/review');
  await page.getByRole('link', { name: '1 draft', exact: true }).click();
  await expect(page.getByRole('navigation', { name: 'Planning pages' }).getByRole('link', { name: /^Recurring/ })).toContainText('1');
  await page.getByRole('article', { name: 'Attention transfer', exact: true }).getByRole('button', { name: 'Discard draft', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(review(page)).toContainText('0');
  await expect(page.getByRole('navigation', { name: 'Planning pages' }).getByRole('link', { name: 'Recurring', exact: true })).toBeVisible();
});

// The shell polls every 30 seconds, so these checks pass only when the write
// itself refreshes the shared read (https://github.com/Rekenraam/rekenraam/issues/252).
test.describe('online connections', () => {
  requireTrading212Stub();
  const instrument = { ticker: 'ATTN', isin: '', currency: 'EUR' };

  test('deleting a connection whose download failed lowers the Review count at once', async ({ page }) => {
    const { csrfToken } = await readyForLedger(page);
    const apiKey = 'e2e-attention-revoked';
    await setTrading212Fills(apiKey, instrument, []);
    const connection = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/import-connections', csrfToken, {
      source: 'trading212', display_name: 'Revoked broker', api_key: apiKey
    });
    await revokeTrading212Key(apiKey);
    await apiJSON(page, 'POST', `/api/v1/import-connections/${connection.id}/refresh`, csrfToken, undefined, [202]);
    // The failed download counts twice: its connection and its import batch.
    await expect.poll(async () => (await apiJSON<{ total_known: number }>(page, 'GET', '/api/v1/attention')).total_known).toBe(2);
    await page.goto('/app/ledger/import?view=connections');
    await expect(review(page)).toHaveAccessibleDescription(/^2 known items/);

    const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name: 'Revoked broker', exact: true }) });
    await row.getByRole('button', { name: 'Delete', exact: true }).click();
    // The row asks first; its confirming button is also named Delete.
    await expect(row).toContainText('Delete this connection?');
    await row.getByRole('button', { name: 'Delete', exact: true }).click();

    await expect(row).toHaveCount(0);
    await expect(review(page)).toHaveAccessibleDescription(/^1 known item/);
  });

  test('an added connection is listed on Review at once', async ({ page }) => {
    await readyForLedger(page);
    const apiKey = 'e2e-attention-added';
    await setTrading212Fills(apiKey, instrument, []);
    await page.goto('/app/ledger/import?view=connections');
    await expect(review(page)).toHaveAccessibleDescription('Items to review: 0');
    await page.getByRole('button', { name: 'Add connection', exact: true }).click();
    await page.getByLabel('Display name', { exact: true }).fill('New broker');
    await page.getByLabel('API key', { exact: true }).fill(apiKey);
    await page.getByRole('button', { name: 'Save connection', exact: true }).click();
    await expect(page.getByRole('cell', { name: 'New broker', exact: true })).toBeVisible();

    await review(page).click();
    await expect(page.getByRole('list', { name: 'Status', exact: true }).getByRole('link', { name: 'New broker', exact: true })).toBeVisible();
  });

  test('a download that fails on the import page shows on its connection at once', async ({ page }) => {
    const { csrfToken } = await readyForLedger(page);
    const apiKey = 'e2e-attention-fetch';
    await setTrading212Fills(apiKey, instrument, []);
    await apiJSON(page, 'POST', '/api/v1/import-connections', csrfToken, {
      source: 'trading212', display_name: 'Failing broker', api_key: apiKey
    });
    await revokeTrading212Key(apiKey);
    await page.goto('/app/ledger/import?view=connections');
    const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name: 'Failing broker', exact: true }) });
    await expect(row).toContainText('Never fetched');

    await row.getByRole('button', { name: 'Import', exact: true }).click();
    await expect(page.getByText('The fetch failed', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Online connections', exact: true }).click();

    await expect(row).toContainText('Failed');
    await expect(row.getByRole('button', { name: 'Refresh', exact: true })).toBeVisible();
  });

  test('a Review count still loading when a connection is deleted is read again', async ({ page }) => {
    const { csrfToken } = await readyForLedger(page);
    const apiKey = 'e2e-attention-first-read';
    await setTrading212Fills(apiKey, instrument, []);
    const connection = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/import-connections', csrfToken, {
      source: 'trading212', display_name: 'Early broker', api_key: apiKey
    });
    await revokeTrading212Key(apiKey);
    await apiJSON(page, 'POST', `/api/v1/import-connections/${connection.id}/refresh`, csrfToken, undefined, [202]);
    await expect.poll(async () => (await apiJSON<{ total_known: number }>(page, 'GET', '/api/v1/attention')).total_known).toBe(2);
    let release!: () => void;
    const released = new Promise<void>(resolve => { release = resolve; });
    let reads = 0;
    // The first read sees the book before the delete and answers after it.
    await page.route('**/api/v1/attention', async route => {
      if (++reads > 1) return route.continue();
      const response = await route.fetch();
      await released;
      await route.fulfill({ response });
    });
    await page.goto('/app/ledger/import?view=connections');
    const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name: 'Early broker', exact: true }) });
    await row.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(row).toContainText('Delete this connection?');
    await row.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(row).toHaveCount(0);

    release();

    await expect(review(page)).toHaveAccessibleDescription(/^1 known item/);
  });

  for (const action of ['Import', 'Refresh'] as const) {
    test(`a download whose ${action} reply was lost shows what was started`, async ({ page }) => {
      const { csrfToken } = await readyForLedger(page);
      const apiKey = `e2e-attention-lost-${action}`;
      await setTrading212Fills(apiKey, instrument, []);
      const connection = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/import-connections', csrfToken, {
        source: 'trading212', display_name: 'Lost broker', api_key: apiKey
      });
      await revokeTrading212Key(apiKey);
      const known = async () => (await apiJSON<{ total_known: number }>(page, 'GET', '/api/v1/attention')).total_known;
      if (action === 'Refresh') {
        await apiJSON(page, 'POST', `/api/v1/import-connections/${connection.id}/refresh`, csrfToken, undefined, [202]);
        await expect.poll(known).toBe(2);
      }
      const after = action === 'Refresh' ? 3 : 2;
      await page.goto('/app/ledger/import?view=connections');
      await expect(review(page)).toHaveAccessibleDescription(action === 'Refresh' ? /^2 known/ : 'Items to review: 0');
      // Drop the reply only once the download has ended.
      await page.route(url => /^\/api\/v1\/(imports|import-connections\/\d+\/refresh)$/.test(url.pathname), async route => {
        await route.fetch();
        await expect.poll(known).toBe(after);
        await route.abort();
      });
      const row = page.getByRole('row').filter({ has: page.getByRole('cell', { name: 'Lost broker', exact: true }) });
      await row.getByRole('button', { name: action, exact: true }).click();

      await expect(page.getByText('The fetch may have started. Check the import history under Files before you try again.')).toBeVisible();
      await expect(row).toContainText('Failed');
      await expect(review(page)).toHaveAccessibleDescription(new RegExp(`^${after} known items`));
    });
  }
});

test('excluding the last row of an import lowers the Review count at once', async ({ page }) => {
  await readyForLedger(page);
  await page.goto('/app/ledger/import');
  await page.locator('input[type="file"]').setInputFiles({
    name: 'one-row.csv', mimeType: 'text/csv', buffer: Buffer.from('Date,Description,Amount\n2026-01-15,Bakery,-12.34\n')
  });
  await page.getByLabel('Mapping name').fill('One row');
  await page.getByRole('button', { name: 'Upload & preview' }).click();
  await expect(review(page)).toHaveAccessibleDescription('Items to review: 1');

  await page.getByRole('checkbox', { name: /Exclude/ }).first().check();
  await page.getByRole('button', { name: 'Check for transactions already entered', exact: true }).click();

  await expect(review(page)).toHaveAccessibleDescription('Items to review: 0');
});

for (const theme of ['light', 'dark'] as const) {
  test(`shared attention reads, retry and phone accessibility in ${theme}`, async ({ page }) => {
    await readyForLedger(page);
    await page.evaluate(value => localStorage.setItem('rekenraam-theme', value), theme);
    let requests = 0;
    let broken = false;
    await page.route('**/api/v1/attention', async route => {
      requests++;
      await route.fulfill(broken ? {
        status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } }
      } : {
        json: { checked_at: '2026-10-30T04:00:00Z', total_known: 0, complete: true, has_failures: false, sources: [], ...freshExtras() }
      });
    });
    const recurringReads: string[] = [];
    page.on('request', request => { if (request.url().includes('/api/v1/recurring/summary')) recurringReads.push(request.url()); });
    await page.goto('/app');
    await expect(review(page)).toContainText('0');
    expect(requests).toBe(1);
    await review(page).click();
    await expect(page.getByText('All clear for the available checks.', { exact: true })).toBeVisible();
    expect(requests).toBe(1); // Header, Home and Review share the shell observer.
    expect(recurringReads).toEqual([]);
    broken = true;
    await page.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(review(page)).toContainText('!');
    await expect(page.getByRole('alert')).toContainText('Could not check');
    await expect(page.getByText('All clear for the available checks.', { exact: true })).toHaveCount(0);
    await page.setViewportSize({ width: 320, height: 844 });
    await expectNoAccessibilityViolations(page, `attention error ${theme} phone`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
    broken = false;
    await page.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(review(page)).toContainText('0');
    await expect(page.getByText('All clear for the available checks.', { exact: true })).toBeVisible();
    await expectNoAccessibilityViolations(page, `attention success ${theme} phone`);
  });
}

test('a failed source remains visible even beside known counts and running work', async ({ page }) => {
  await readyForLedger(page);
  await page.route('**/api/v1/attention', route => route.fulfill({ json: {
    checked_at: '2026-10-30T04:00:00Z', total_known: 2, complete: false, has_failures: true, ...freshExtras(),
    sources: [
      { id: 'imports', unit: 'batch', state: 'ready', status: '', count: 2, failed: false },
      { id: 'backups', unit: 'latest_run', state: 'error', status: '', count: null, failed: false, error_code: 'INTERNAL_ERROR' },
      { id: 'self_check', unit: 'latest_run', state: 'loading', status: 'running', count: null, failed: false }
    ]
  } }));
  await page.goto('/app/review');
  await expect(review(page)).toHaveAccessibleName('Review !');
  await expect(review(page)).toHaveAccessibleDescription('2 known items · a check failed');
  await expect(page.getByRole('list', { name: 'Needs action', exact: true }).getByRole('link', { name: '2 imports', exact: true })).toBeVisible();
  await expect(page.getByText('Could not check this source.', { exact: false })).toBeVisible();
  await expect(page.getByText('Work is running;', { exact: false })).toBeVisible();
  await expect(page.getByText('All clear for the available checks.', { exact: true })).toHaveCount(0);
});

test('Review status reads a fresh book as setup prompts and refreshes rates for real', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  // Manual-only: the refresh below must not contact a provider.
  const { sources } = await apiJSON<{ sources: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/pricing/sources');
  await apiJSON(page, 'PUT', '/api/v1/pricing/policy', csrfToken, {
    default_source_id: sources.find(source => source.code === 'manual')!.id, refresh_enabled: false,
    change_reason: 'Synthetic manual-only status fixture'
  });
  await page.goto('/app/review');
  const status = page.getByRole('list', { name: 'Status', exact: true });
  const backups = status.locator('li').filter({ has: page.getByRole('link', { name: 'Backups', exact: true }) });
  await expect(backups).toContainText('No backup yet.');
  await expect(backups).toContainText('Keeps the latest 14 backups.');
  await expect(page.getByText('No online connections yet.', { exact: false })).toBeVisible();
  await expect(page.getByText('Nothing to note.', { exact: true })).toBeVisible();
  const refresh = status.locator('li').filter({ has: page.getByRole('link', { name: 'Price and exchange-rate refresh', exact: true }) });
  await expect(refresh).toContainText('No refresh yet.');
  const posted = page.waitForRequest(request => request.method() === 'POST' && request.url().endsWith('/api/v1/pricing/refresh/run'));
  await page.getByRole('button', { name: 'Refresh all', exact: true }).click();
  expect((await posted).postDataJSON()).toEqual({ trigger: 'manual' });
  await expect(refresh).toContainText('Refresh started.');
  await expect(refresh).toContainText('Last succeeded');
  await expect(page.getByText('All clear for the available checks.', { exact: true })).toBeVisible();
});

for (const theme of ['light', 'dark'] as const) {
  test(`Review status keeps a failed refresh visible and is accessible on a phone in ${theme}`, async ({ page }) => {
    await readyForLedger(page);
    await page.evaluate(value => localStorage.setItem('rekenraam-theme', value), theme);
    const extras = freshExtras();
    extras.notes = [{ id: 'reconciliation', state: 'ready', count: 2, never_count: 0, out_of_date_after_days: 60, oldest_date: '2026-08-31' }];
    extras.status.time_zone = 'Europe/Amsterdam';
    extras.status.market_sources = [{ ...run, id: 7, name: 'Price feed', prices: true, fx_rates: false, last_success_at: '2026-10-29T16:00:00Z' } as never];
    extras.status.connections = [{ ...run, id: 3, name: 'Synthetic broker', source_kind: 'trading212', last_success_at: '2026-10-28T09:00:00Z', last_failure_at: '2026-10-30T03:00:00Z', latest_status: 'failed' } as never];
    await page.route('**/api/v1/attention', route => route.fulfill({ json: {
      checked_at: '2026-10-30T04:00:00Z', total_known: 1, complete: true, has_failures: true, ...extras,
      sources: [{ id: 'connections', unit: 'connection', state: 'ready', status: '', count: 1, failed: true }]
    } }));
    await page.route('**/api/v1/import-connections/3/refresh', route => route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'Unavailable' } } }));
    let queued: unknown;
    await page.route('**/api/v1/pricing/quotes/refresh', route => { queued = route.request().postDataJSON(); return route.fulfill({ status: 202, json: { queued_count: 2 } }); });
    await page.setViewportSize({ width: 320, height: 844 });
    await page.goto('/app');
    await review(page).click();
    await expect(page).toHaveURL('/app/review');
    await expect(review(page)).toHaveAccessibleName('Review !');
    await expect(page.getByRole('list', { name: 'Needs action', exact: true }).getByRole('link', { name: '1 connection download failed', exact: true })).toBeVisible();
    await expect(page.getByRole('list', { name: 'Notes', exact: true })).toContainText("2 accounts' reconciliations are out of date");
    const broker = page.getByRole('list', { name: 'Status', exact: true }).locator('li').filter({ has: page.getByRole('link', { name: 'Synthetic broker', exact: true }) });
    await expect(broker).toContainText('Failed Oct 30, 2026, 4:00 AM'); // Owner time zone, not the browser's.
    await page.getByRole('button', { name: 'Refresh Price feed', exact: true }).click();
    await expect(page.getByText('2 price refreshes queued.', { exact: true })).toBeVisible();
    expect(queued).toEqual({ source_id: 7 });
    await page.getByRole('button', { name: 'Refresh Synthetic broker', exact: true }).click();
    await expect(broker.getByRole('alert')).toContainText('Refresh failed');
    await expect(page.getByText('All clear for the available checks.', { exact: true })).toHaveCount(0);
    await expectNoAccessibilityViolations(page, `review status ${theme} phone`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
  });
}
