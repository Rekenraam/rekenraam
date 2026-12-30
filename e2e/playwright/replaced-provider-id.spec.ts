import type { Page } from '@playwright/test';
import { expect, test } from './support/owned-book';
import { apiJSON } from './support/api';
import { expectNoAccessibilityViolations } from './support/a11y';
import { daysFromTodayISO } from './support/dates';
import { readyForLedger } from './support/ledger';
import { setProviderQuote } from './support/provider-quotes';

test.use({ viewport: { width: 390, height: 844 } });

/** An instrument whose quotes the app fetches with `symbol`, and its editor. */
async function quotedInstrument(page: Page, code: string, symbol: string) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const { currencies } = await apiJSON<{ currencies: Array<{ id: number; code: string }> }>(page, 'GET', '/api/v1/currencies');
  const currency = currencies.find((item) => item.id === currencyID)!.code;
  const stored = { commodity_code: code, display_name: 'Quoted company', symbol: 'QC', mic: 'XNAS', instrument_type: 'stock', quantity_scale: 0, price_scale: 2, quote_commodity_id: currencyID };
  const instrument = await apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    ...stored, quote_identifiers: { twelve_data_symbol: symbol }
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

  const open = page.getByRole('button', { name: `Quoted company (${code})` });
  /** A save that gets no answer, whether it was made or never arrived. */
  const loseSave = async (made = true) => {
    const patch = `**/api/v1/investments/instruments/${instrument.id}`;
    let lose = () => {};
    const lost = new Promise<void>((resolve) => { lose = resolve; });
    const sent = page.waitForRequest((request) => request.method() === 'PATCH');
    await page.route(patch, async (route) => {
      if (route.request().method() !== 'PATCH') return route.fallback();
      if (made) await route.fetch();
      await lost;
      return route.abort();
    });
    await form.getByRole('button', { name: 'Save instrument' }).click();
    // Its answer belongs to this instrument, so no other can be opened yet.
    await expect(open).toBeDisabled();
    await expect(page.getByRole('button', { name: 'Add instrument', exact: true })).toBeDisabled();
    lose();
    await expect(page.getByRole('alert').filter({ hasText: 'connect' })).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await page.unroute(patch);
    const request = await sent;
    return { headers: await request.allHeaders(), data: request.postData()! };
  };
  /** Another window changes the ID; this editor keeps showing the old one. */
  const changeElsewhere = async (symbol: string) => {
    await apiJSON(page, 'PATCH', `/api/v1/investments/instruments/${instrument.id}`, csrfToken, { ...stored, quote_identifiers: { twelve_data_symbol: symbol } });
  };
  return { csrfToken, instrument, sourceID, prices, refresh, form, providerID, save, loseSave, changeElsewhere, question, keep, open };
}

// https://github.com/Rekenraam/rekenraam/issues/379
test('correcting a provider ID asks what to do with the prices stored under the old one', async ({ page }) => {
  const code = `E2EQUOTE${Date.now()}`;
  const [rightID, wrongID, lastID] = [`${code}A`, `${code}B`, `${code}C`];
  const { prices, refresh, form, providerID, save, loseSave, changeElsewhere, question, keep } = await quotedInstrument(page, code, wrongID);
  await refresh(wrongID, -5, '640');
  await refresh(wrongID, -3, '650');

  // The question must not depend on the list of sources, so it stays away.
  let answerSources = () => {};
  const sourcesAnswered = new Promise<void>((resolve) => { answerSources = resolve; });
  await page.route('**/api/v1/pricing/sources', async (route) => { await sourcesAnswered; await route.continue(); });
  await page.goto('/app/investments/instruments');
  await page.getByRole('button', { name: `Quoted company (${code})` }).click();
  await form.getByLabel('Symbol', { exact: true }).fill('QC2');
  await save();
  await expect(form.getByRole('button', { name: 'Save instrument' })).toBeEnabled();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  // This save is made but its answer is lost, so the next one replaces nothing.
  await providerID.fill(rightID);
  await loseSave();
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
  await changeElsewhere(wrongID);
  await refresh(wrongID, -2, '660');
  await expect(providerID).toHaveValue(rightID);
  await providerID.fill(lastID);
  await save();
  await expect(question(wrongID)).toContainText('Twelve Data stored 1 price under this ID');
  await keep(wrongID).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(earlier.getByRole('listitem')).toHaveText([new RegExp(rightID), new RegExp(wrongID)]);
});

// The question is asked once, right after the save, so it has to survive what
// can go wrong between the save and the answer.
test('the question about earlier prices survives a lost answer, a failed read and a withdrawal elsewhere', async ({ page }) => {
  const code = `E2EQUOTE${Date.now()}`;
  const [firstID, otherID, lastID] = [`${code}A`, `${code}B`, `${code}C`];
  const { csrfToken, instrument, sourceID, refresh, form, providerID, save, loseSave, changeElsewhere, question, keep, open } = await quotedInstrument(page, code, firstID);
  await refresh(firstID, -5, '640');
  await page.goto('/app/investments/instruments');
  await open.click();

  // A save that has not arrived is not made later: the owner corrected the ID,
  // and the corrected form is refused.
  await providerID.fill(otherID);
  const delayed = await loseSave(false);
  await providerID.fill(lastID);
  const name = form.getByLabel('Name', { exact: true });
  await name.fill(' ');
  await form.getByRole('button', { name: 'Save instrument' }).click();
  await expect(page.getByRole('alert')).toContainText('check the highlighted values');
  const { identifiers } = await apiJSON<{ identifiers: Record<string, string> }>(page, 'GET', `/api/v1/investments/instruments/${instrument.id}`);
  expect(identifiers.twelve_data_symbol).toBe(firstID);

  // The owner leaves the page, comes back and saves the instrument again.
  await page.getByRole('link', { name: 'View activity for Quoted company' }).click();
  await page.waitForURL(`**/app/investments/instruments/${instrument.commodity_id}`);
  await page.goBack();
  await open.click();
  await expect(providerID).toHaveValue(firstID);

  const read = '**/api/v1/pricing/replaced-ids?*';
  await page.route(read, (route) => route.fulfill({ status: 503, json: { error: { code: 'INTERNAL_ERROR', message: 'unavailable' } } }));
  await providerID.fill(lastID);
  await save();
  const earlier = page.getByRole('region', { name: 'Prices from earlier provider IDs' });
  const retry = earlier.getByRole('button', { name: 'Try again' });
  await expect(retry).toBeEnabled({ timeout: 15_000 });
  await expect(page.getByRole('dialog')).toHaveCount(0);

  // Only now the first save arrives. It must not undo the newer one.
  const late = await page.request.fetch(`/api/v1/investments/instruments/${instrument.id}`, { method: 'PATCH', headers: delayed.headers, data: delayed.data });
  expect(late.status()).toBe(409);

  // The lost save replaces the other window's ID, which this editor never saw.
  await changeElsewhere(otherID);
  await refresh(otherID, -3, '30');
  await loseSave();
  await save();
  await expect(retry).toBeEnabled({ timeout: 15_000 });
  await expect(page.getByRole('dialog')).toHaveCount(0);

  await page.unroute(read);
  await retry.click();
  await expect(question(firstID)).toBeVisible();
  const { replaced_ids } = await apiJSON<{ replaced_ids: Array<{ provider_series_id: string; token: string }> }>(page, 'GET', `/api/v1/pricing/replaced-ids?commodity_id=${instrument.commodity_id}`);
  await apiJSON(page, 'POST', '/api/v1/pricing/replaced-ids/void', csrfToken, {
    commodity_id: instrument.commodity_id, source_id: sourceID, provider_series_id: firstID, void_reason: 'Wrong company',
    expected_impact: replaced_ids.find((group) => group.provider_series_id === firstID)!.token
  });
  // The provider's health changes right after the list is read again, and the
  // page then refreshes the list once more. The dialog waits for that answer.
  const health = '**/api/v1/pricing/source-health';
  const reread = page.waitForResponse((response) => response.url().includes('/api/v1/pricing/replaced-ids?'));
  await page.route(health, async (route) => {
    const response = await route.fetch();
    const body = await response.json() as { sources: Array<{ updated_at: string }> };
    await reread;
    for (const source of body.sources) source.updated_at = new Date().toISOString();
    await route.fulfill({ response, json: body });
  });
  await question(firstID).getByRole('button', { name: 'Withdraw prices' }).click();
  await expect(question(otherID)).toContainText(`No prices from ${firstID} are left to withdraw.`);
  await expect(question(otherID).getByRole('alert')).toBeVisible();
  await page.unroute(health);
  await expectNoAccessibilityViolations(page, 'next replaced provider ID question');
  await keep(otherID).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(earlier.getByRole('listitem')).toHaveText([new RegExp(otherID)]);
});
