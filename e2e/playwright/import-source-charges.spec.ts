import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { readyForLedger } from './support/ledger';
import { todayISO } from './support/dates';
import { expectNoAccessibilityViolations } from './support/a11y';
import { requireTrading212Stub, setTrading212Fills, type StubFill } from './support/trading212';

/**
 * [#244](https://github.com/Rekenraam/rekenraam/issues/244): the fees and taxes
 * Trading 212 sends with a trade are readable in the import review on a phone,
 * and a later change to them alone is reported without offering a correction.
 */

requireTrading212Stub();
test.use({ viewport: { width: 390, height: 844 } });

test('fees sent with an imported trade show on a phone and a fee-only change offers no correction', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const currencies = await apiJSON<{ currencies: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/currencies');
  const currency = currencies.currencies.find((candidate) => candidate.id === currencyID)!.code;
  const suffix = `FEE${Date.now()}`;
  const date = todayISO();
  const cash = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Fee cash ${suffix}`, account_class: 'asset', account_kind: 'brokerage_cash',
    default_commodity_id: currencyID, allows_postings: true, opened_on: '2020-01-01', effective_from: '2020-01-01'
  });
  const apiKey = `e2e-${suffix}`;
  const instrument = { ticker: `${suffix}_US_EQ`, isin: '', currency };
  const fill = (stampDuty: number): StubFill => ({
    id: 1, side: 'BUY', quantity: '1', price: '100', netValue: '-101.75', date,
    taxes: [
      { name: 'STAMP_DUTY_RESERVE_TAX', quantity: stampDuty, currency, chargedAt: `${date}T10:00:00Z` },
      { name: 'SOME_NEW_LEVY', quantity: 1.25, currency, chargedAt: `${date}T10:00:00Z` }
    ]
  });
  await setTrading212Fills(apiKey, instrument, [fill(0.55)]);
  const connection = `Fee broker ${suffix}`;
  await apiJSON(page, 'POST', '/api/v1/import-connections', csrfToken, {
    source: 'trading212', display_name: connection, api_key: apiKey, cash_account_id: cash.id
  });
  const fetchRows = async (action: 'Import' | 'Re-fetch full history') => {
    await page.goto('/app/ledger/import?view=connections');
    await page.getByRole('row').filter({ hasText: connection }).getByRole('button', { name: action, exact: true }).click();
    await expect(page.getByRole('button', { name: 'Commit to ledger' })).toBeVisible({ timeout: 15_000 });
  };

  await fetchRows('Import');
  const charges = page.getByRole('list', { name: 'Fees and taxes sent by the provider' });
  await expect(charges.getByRole('listitem')).toHaveText([`Stamp duty reserve tax ${currency} 0.55`, `SOME_NEW_LEVY ${currency} 1.25`]);
  await charges.scrollIntoViewIfNeeded();
  // Not 1: a scroll to a fraction of a pixel measures a fully shown list as 0.998.
  await expect(charges).toBeInViewport({ ratio: 0.99 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await expectNoAccessibilityViolations(page, 'Import review with provider fees on a phone');
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('Import complete')).toBeVisible();

  await setTrading212Fills(apiKey, instrument, [fill(0.65)]);
  await fetchRows('Re-fetch full history');
  await expect(page.getByText('Fees or exchange rate changed at the provider.', { exact: false })).toBeVisible();
  await expect(charges.getByRole('listitem').first()).toHaveText(`Stamp duty reserve tax ${currency} 0.65`);
  await expect(page.getByRole('link', { name: 'Open original transaction' })).toBeVisible();
  await expect(page.getByRole('button', { name: /^Correct/ })).toHaveCount(0);
});
