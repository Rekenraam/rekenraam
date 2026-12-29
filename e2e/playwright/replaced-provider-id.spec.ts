import { expect, test } from './support/owned-book';
import { apiJSON } from './support/api';
import { expectNoAccessibilityViolations } from './support/a11y';
import { daysFromTodayISO } from './support/dates';
import { readyForLedger } from './support/ledger';
import { setProviderQuote } from './support/provider-quotes';

test.use({ viewport: { width: 390, height: 844 } });

// https://github.com/Rekenraam/rekenraam/issues/379
test('correcting a provider ID asks what to do with the prices stored under the old one', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const { currencies } = await apiJSON<{ currencies: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/currencies');
  const currency = currencies.find((item) => item.id === currencyID)!.code;
  const code = `E2EQUOTE${Date.now()}`;
  const [rightID, wrongID, lastID] = [`${code}A`, `${code}B`, `${code}C`];
  const stored = { commodity_code: code, display_name: 'Quoted company', symbol: 'QC', mic: 'XNAS', instrument_type: 'stock', quantity_scale: 0, price_scale: 2, quote_commodity_id: currencyID };
  const instrument = await apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    ...stored, quote_identifiers: { twelve_data_symbol: wrongID }
  });
  const { sources } = await apiJSON<{ sources: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/pricing/sources');
  const sourceID = sources.find((source) => source.code === 'twelve_data')!.id;
  await apiJSON(page, 'POST', '/api/v1/pricing/source-assignments', csrfToken, {
    commodity_id: instrument.commodity_id, quote_commodity_id: currencyID, source_id: sourceID, effective_from: daysFromTodayISO(-30)
  });
  type Price = { valuation_date: string; voided_at?: string; void_reason?: string };
  const prices = async () => (await apiJSON<{ prices: Price[] }>(page, 'GET',
    `/api/v1/pricing/history?base_commodity_id=${instrument.commodity_id}&quote_commodity_id=${currencyID}&include_voided=true`)).prices;
  /** Has the app's own refresh store the close the provider gives the symbol. */
  const refresh = async (symbol: string, days: number, close: string) => {
    const date = daysFromTodayISO(days);
    await setProviderQuote(symbol, { date, close, currency });
    await expect.poll(async () => {
      await apiJSON(page, 'POST', '/api/v1/pricing/quotes/refresh', csrfToken, { source_id: sourceID }, [202]);
      return (await prices()).some((price) => price.valuation_date === date);
    }).toBe(true);
  };
  await refresh(wrongID, -5, '640');
  await refresh(wrongID, -3, '650');

  // The question must not depend on the list of sources, so it stays away.
  let answerSources = () => {};
  const sourcesAnswered = new Promise<void>((resolve) => { answerSources = resolve; });
  await page.route('**/api/v1/pricing/sources', async (route) => { await sourcesAnswered; await route.continue(); });
  await page.goto('/app/investments/instruments');
  await page.getByRole('button', { name: `Quoted company (${code})` }).click();
  const form = page.getByRole('form', { name: 'Edit instrument', exact: true });
  const providerID = form.getByLabel('Twelve Data', { exact: false });
  const save = async () => {
    const saved = page.waitForResponse((response) => response.request().method() === 'PATCH' && response.url().endsWith(`/instruments/${instrument.id}`));
    await form.getByRole('button', { name: 'Save instrument' }).click();
    expect((await saved).status()).toBe(200);
    await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  };
  const question = (id: string) => page.getByRole('dialog', { name: `Keep the prices from ${id}?` });
  const keep = (id: string) => question(id).getByRole('button', { name: 'Keep prices' });

  await form.getByLabel('Symbol', { exact: true }).fill('QC2');
  await save();
  await expect(form.getByRole('button', { name: 'Save instrument' })).toBeEnabled();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  // This save is made but its answer is lost, so the next one replaces nothing.
  await providerID.fill(rightID);
  const patch = `**/api/v1/investments/instruments/${instrument.id}`;
  await page.route(patch, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    await route.fetch();
    return route.abort();
  });
  await form.getByRole('button', { name: 'Save instrument' }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.unroute(patch);
  await save();
  await expect(question(wrongID)).toContainText('Twelve Data stored 2 prices under this ID');
  await expect(question(wrongID)).toContainText('650');
  await expect(keep(wrongID)).toBeFocused();
  await expectNoAccessibilityViolations(page, 'replaced provider ID question');
  await keep(wrongID).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  answerSources();

  const earlier = page.getByRole('region', { name: 'Prices from earlier provider IDs' });
  const notice = page.getByText(`from the earlier ID ${wrongID}`);
  await expect(earlier).toContainText('2 prices');
  await refresh(rightID, -4, '30');
  await expect(notice).toBeVisible({ timeout: 15_000 });

  await earlier.getByRole('button', { name: `Review prices from ${wrongID}` }).click();
  await expect(question(wrongID).getByLabel('Reason (required)')).toHaveValue(`Wrong provider ID: ${wrongID}`);
  await question(wrongID).getByRole('button', { name: 'Withdraw prices' }).click();
  await expect(earlier.getByRole('status')).toHaveText('2 prices withdrawn.');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(notice).toHaveCount(0);
  expect((await prices()).filter((price) => price.voided_at).map((price) => price.void_reason)).toEqual(Array(2).fill(`Wrong provider ID: ${wrongID}`));

  // Another window changes the ID while this editor still shows the right one:
  // the save replaces that ID, so only its prices are asked about.
  await apiJSON(page, 'PATCH', `/api/v1/investments/instruments/${instrument.id}`, csrfToken, { ...stored, quote_identifiers: { twelve_data_symbol: wrongID } });
  await refresh(wrongID, -2, '660');
  await expect(providerID).toHaveValue(rightID);
  await providerID.fill(lastID);
  await save();
  await expect(question(wrongID)).toContainText('Twelve Data stored 1 price under this ID');
  await keep(wrongID).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(earlier.getByRole('listitem')).toHaveText([new RegExp(rightID), new RegExp(wrongID)]);
});
