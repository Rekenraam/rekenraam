import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { expectNoAccessibilityViolations } from './support/a11y';
import { daysFromTodayISO } from './support/dates';
import { readyForLedger } from './support/ledger';

test.use({ viewport: { width: 390, height: 844 } });

// https://github.com/Rekenraam/rekenraam/issues/379
test('correcting a provider ID asks what to do with the prices stored under the old one', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = `replaced${Date.now()}`;
  const wrongID = `bitcoin-${suffix}`;
  const instrument = await apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    commodity_code: suffix.toUpperCase(), display_name: `Ether ${suffix}`, symbol: 'ETH', instrument_type: 'crypto', quantity_scale: 8, price_scale: 8,
    quote_commodity_id: currencyID, quote_identifiers: { coingecko_id: wrongID }
  });
  const { sources } = await apiJSON<{ sources: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/pricing/sources');
  const sourceID = sources.find((source) => source.code === 'coingecko')!.id;
  // What the quote refresh stores, without contacting a provider.
  for (const [days, value] of [[-3, 64000], [-1, 65000]]) {
    await apiJSON(page, 'POST', '/api/v1/pricing/prices', csrfToken, {
      base_commodity_id: instrument.commodity_id, quote_commodity_id: currencyID, source_id: sourceID, quote_type: 'spot_mid', adjustment_basis: 'raw',
      price_value: value, price_scale: 0, valuation_date: daysFromTodayISO(days), provider_series_id: wrongID, provider_observation_id: `quote:${suffix}${days}`,
      derivation: {}, series_metadata: {}, metadata: {}
    });
  }
  // Only a provider refresh writes source health, so its notice is stubbed.
  await page.route('**/api/v1/pricing/source-health', (route) => route.fulfill({ json: { failed_background_work: [], sources: [{
    id: 1, book_id: 1, commodity_id: instrument.commodity_id, quote_commodity_id: currencyID, source_id: sourceID, status: 'ok',
    last_success_date: daysFromTodayISO(-2), updated_at: `${daysFromTodayISO(-1)}T12:00:00Z`, replaced_id_price: { provider_series_id: wrongID, valuation_date: daysFromTodayISO(-1) }
  }] } }));

  await page.goto('/app/investments/instruments');
  await page.getByRole('button', { name: `Ether ${suffix} (${suffix.toUpperCase()})` }).click();
  const form = page.getByRole('form', { name: 'Edit instrument', exact: true });
  const save = async () => {
    const saved = page.waitForResponse((response) => response.request().method() === 'PATCH' && response.url().endsWith(`/instruments/${instrument.id}`));
    await form.getByRole('button', { name: 'Save instrument' }).click();
    expect((await saved).status()).toBe(200);
    await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  };
  const dialog = page.getByRole('dialog', { name: `Keep the prices from ${wrongID}?` });
  await expect(page.getByText(`from the earlier ID ${wrongID}`)).toBeVisible();

  await form.getByLabel('Symbol', { exact: true }).fill('ETH2');
  await save();
  await expect(form.getByRole('button', { name: 'Save instrument' })).toBeEnabled();
  await expect(dialog).toHaveCount(0);

  await form.getByLabel('CoinGecko coin ID', { exact: false }).fill('ethereum');
  await save();
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('CoinGecko stored 2 prices under this ID');
  await expect(dialog).toContainText('65,000');
  await expect(dialog.getByRole('button', { name: 'Keep prices' })).toBeFocused();
  await expectNoAccessibilityViolations(page, 'replaced provider ID question');
  await dialog.getByRole('button', { name: 'Keep prices' }).click();
  await expect(dialog).toHaveCount(0);

  const earlier = page.getByRole('region', { name: 'Prices from earlier provider IDs' });
  await expect(earlier).toContainText('2 prices');
  await earlier.getByRole('button', { name: `Review prices from ${wrongID}` }).click();
  await expect(dialog.getByLabel('Reason (required)')).toHaveValue(`Wrong provider ID: ${wrongID}`);
  await dialog.getByRole('button', { name: 'Withdraw prices' }).click();
  await expect(earlier.getByRole('status')).toHaveText('2 prices withdrawn.');
  await expect(dialog).toHaveCount(0);

  const history = await apiJSON<{ prices: Array<{ voided_at?: string; void_reason?: string }> }>(page, 'GET',
    `/api/v1/pricing/history?base_commodity_id=${instrument.commodity_id}&quote_commodity_id=${currencyID}&include_voided=true`);
  expect(history.prices.map((price) => [Boolean(price.voided_at), price.void_reason])).toEqual(Array(2).fill([true, `Wrong provider ID: ${wrongID}`]));
});
