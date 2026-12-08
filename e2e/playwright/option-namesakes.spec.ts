import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { test as ownedBookTest } from './support/owned-book';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';
import { daysFromTodayISO } from './support/dates';
import { openInvestmentActivity } from './support/investment-entry';

// Bug class 97 sweep: an option's text, which is also its accessible name,
// identifies one object. Account names need not be unique, and a category's
// only among its siblings, so transaction entry once offered two identical
// *Fees* categories and two identical *Wallet* accounts, and the pick was a
// guess. Options that read the same now show what tells them apart, and the
// chosen category keeps it.

const entryDialog = (page: Page) => page.getByRole('dialog', { name: 'New transaction', exact: true });

// A valid name long enough that a phone cannot fit it with its parent on one line.
const fees = 'Monthly account maintenance fees';

// The whole text is on screen: wrapped, never cut off with an ellipsis.
const fitsItsBox = (element: Element) => element.scrollWidth <= element.clientWidth;

// Random letters, not a timestamp: a phone and a desktop run share a worker's
// book, and these names must not read like another run's (bug class 96).
function distinctWord(): string {
  return Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join('');
}

async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const word = distinctWord();
  const category = (name: string, parent?: number) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `${name} ${word}`, category_type: 'expense', allows_postings: parent !== undefined,
    ...(parent ? { parent_category_id: parent } : {})
  });
  const bank = await category('Bank');
  const brokerage = await category('Brokerage');
  await category(fees, bank.id);
  await category(fees, brokerage.id);
  const wallets = [
    await createCashAccount(page, csrfToken, `Wallet ${word}`, currencyID),
    await createCashAccount(page, csrfToken, `Wallet ${word}`, currencyID)
  ];
  const codes = await Promise.all(wallets.map(wallet =>
    apiJSON<{ code?: string }>(page, 'GET', `/api/v1/accounts/${wallet.id}`, csrfToken).then(account => account.code?.trim() ?? '')));
  return { word, wallets, codes };
}

for (const viewport of [{ width: 1280, height: 900, name: 'desktop' }, { width: 390, height: 844, name: 'phone' }]) {
  test(`entry tells same-named categories and accounts apart on ${viewport.name}`, async ({ page }) => {
    const { word, wallets, codes } = await seed(page);
    await page.setViewportSize(viewport);
    await page.goto('/app');
    await page.locator('#main-content').focus();
    await page.keyboard.press('n');
    const entry = entryDialog(page);
    await expect(entry).toBeVisible();

    // Two accounts named Wallet: each option names its code, else its number.
    const expected = wallets.map((wallet, index) => `Wallet ${word} (${codes[index] && codes[0] !== codes[1] ? codes[index] : `#${wallet.id}`})`);
    const account = entry.getByRole('combobox', { name: 'Account', exact: true });
    await expect(account.locator('option').filter({ hasText: word })).toHaveText(expected);
    await account.selectOption({ label: expected[1] });
    await expect(account).toHaveValue(String(wallets[1].id));

    // Two same-named categories under different parents: each names its
    // parent, in full on a phone too, and the chosen one keeps it.
    await entry.getByPlaceholder('Search categories').fill(`${fees} ${word}`);
    const options = entry.getByRole('listbox', { name: 'Category', exact: true }).getByRole('option');
    const labels = [`${fees} ${word} (Bank ${word})`, `${fees} ${word} (Brokerage ${word})`];
    await expect(options).toHaveCount(2);
    await expect(options).toContainText(labels);
    for (const option of await options.all()) {
      expect(await option.locator('span').first().evaluate(fitsItsBox)).toBe(true);
    }
    await expectNoAccessibilityViolations(page, `entry namesakes ${viewport.name}`);
    await options.filter({ hasText: labels[1] }).click();
    const chosen = entry.getByText(labels[1], { exact: true });
    await expect(chosen).toBeVisible();
    expect(await chosen.evaluate(fitsItsBox)).toBe(true);
  });
}

test('report filters show same-named categories apart without scrolling sideways on a phone', async ({ page }) => {
  const { word } = await seed(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/app/reports/spending');
  const filter = page.locator('details', { has: page.locator('summary', { hasText: 'Categories' }) });
  await filter.locator('summary').click();
  await filter.getByPlaceholder('Search').fill(`${fees} ${word}`);
  const choices = filter.locator('label', { has: page.locator('input[type="checkbox"]') });
  await expect(choices).toHaveText([`${fees} ${word} (Bank ${word})`, `${fees} ${word} (Brokerage ${word})`]);
  for (const choice of await choices.all()) {
    const box = await choice.boundingBox();
    expect(box && box.x + box.width).toBeLessThanOrEqual(390);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await expectNoAccessibilityViolations(page, 'report filter namesakes phone');
});

// A system account is shown by its role's name: an owner's account named like
// that (*Transfer*) must not make two split choices read the same. A book of
// its own, so no other test meets an account named Transfer.
ownedBookTest('a split never offers an account that reads like a system account', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const transfer = await createCashAccount(page, csrfToken, 'Transfer', currencyID);
  await page.goto('/app/planning/recurring');
  await page.getByRole('button', { name: 'New template', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Recurring review' });
  await dialog.getByRole('button', { name: 'Use split entry', exact: true }).click();
  const line = dialog.getByRole('combobox', { name: 'Account', exact: true }).first();
  const options = line.locator('option', { hasText: /^\s*Transfer\b/ });
  await expect(options).toHaveCount(2);
  const texts = (await options.allTextContents()).map((text) => text.trim().toLowerCase());
  expect(new Set(texts).size).toBe(2);
  await expect(line.locator(`option[value="${transfer.id}"]`)).toHaveText(`Transfer (#${transfer.id})`);
  expect(texts.some((text) => text.includes('transfer_clearing'))).toBe(false);
});

// Instrument display names need not be unique either: two share classes or
// two listings of one fund (#129). Holding both once made the corporate-action
// forms offer two identical new instruments; the position pickers now name
// each holding's listing too. On a phone the closed select cuts a long label
// off before its ticker, so the chosen label is repeated in full beneath it,
// and the preview keeps the ticker the picker showed.
test('position and new-instrument pickers tell same-named instruments apart on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { csrfToken, currencyID } = await readyForLedger(page);
  const word = distinctWord();
  const openedOn = daysFromTodayISO(-30);
  const cash = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Namesake cash ${word}`, account_class: 'asset', account_kind: 'brokerage_cash',
    default_commodity_id: currencyID, allows_postings: true, opened_on: openedOn, effective_from: openedOn
  });
  // Long enough that a phone's closed select cannot show the ticker after it.
  const fund = `Global Equity Accumulating Index Fund ${word}`;
  const bonds = `Bonds ${word}`;
  const instrument = (symbol: string, name = fund) => apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
    commodity_code: symbol, instrument_type: 'etf', display_name: name, symbol,
    quote_commodity_id: currencyID, trading_commodity_id: currencyID, quantity_scale: 0, price_scale: 2, effective_from: openedOn
  });
  const symbols = ['A', 'B', 'C'].map(letter => `${letter}${word}`.toUpperCase());
  const listings = [await instrument(symbols[0]), await instrument(symbols[1]), await instrument(symbols[2])];
  const bond = await instrument(`D${word}`.toUpperCase(), bonds);
  // A holding account holds one instrument. Two listings and the bond are
  // held; the third listing's own holding, empty, receives it in an exchange.
  const holding = async (listing: { id: number; commodity_id: number }, name: string, bought: boolean) => {
    const created = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/holding-accounts', csrfToken, {
      instrument_id: listing.id, name: `${name} ${word}`, opened_on: openedOn, effective_from: openedOn
    });
    if (bought) {
      await apiJSON(page, 'POST', '/api/v1/investments/buy', csrfToken, {
        transaction_date: daysFromTodayISO(-20), commodity_id: listing.commodity_id, holding_account_id: created.id,
        cash_account_id: cash.id, quantity_value: '10', quantity_scale: 0, cash_amount_value: '10000',
        cash_amount_scale: 2, cash_commodity_id: currencyID, cost_basis_method: 'fifo'
      });
    }
    return created;
  };
  const holdings = [await holding(listings[0], 'Holding 1', true), await holding(listings[1], 'Holding 2', true)];
  const bondHolding = await holding(bond, 'Bond holding', true);
  await holding(listings[2], 'Holding 3', false);
  const held = [`Holding 1 ${word} · ${fund} (${symbols[0]})`, `Holding 2 ${word} · ${fund} (${symbols[1]})`];
  const fitsItsBox = (element: Element) => element.scrollWidth <= element.clientWidth;
  const expectChosen = async (select: ReturnType<Page['getByLabel']>, label: string) => {
    const chosen = page.locator(`#${await select.getAttribute('id')}-chosen`);
    await expect(chosen).toHaveText(label);
    expect(await chosen.evaluate(fitsItsBox)).toBe(true);
  };

  for (const form of [
    { activity: 'Record spin-off', holding: 'Parent holding', instrument: 'Distributed instrument' },
    { activity: 'Record cash-and-stock merger', holding: 'Holding to merge', instrument: 'New instrument' },
    { activity: 'Record share exchange', holding: 'Holding to exchange', instrument: 'New instrument' }
  ]) {
    await page.goto('/app/investments');
    await openInvestmentActivity(page, form.activity);
    const holdingSelect = page.getByLabel(form.holding, { exact: true });
    await expect(holdingSelect.locator('option').filter({ hasText: fund })).toHaveText(held);
    await holdingSelect.selectOption({ label: held[1] });
    await expect(holdingSelect).toHaveValue(`${holdings[1].id}:${listings[1].commodity_id}`);
    await expectChosen(holdingSelect, held[1]);
    // The held listing is not its own successor. The other two namesakes
    // name their symbols; a name no other option shares stays plain.
    const offered = page.getByLabel(form.instrument, { exact: true });
    await expect(offered.locator('option').filter({ hasText: word })).toHaveText([`${fund} (${symbols[0]})`, `${fund} (${symbols[2]})`, bonds]);
    await offered.selectOption({ label: `${fund} (${symbols[2]})` });
    await expect(offered).toHaveValue(String(listings[2].commodity_id));
    await expectChosen(offered, `${fund} (${symbols[2]})`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  }

  // The exchange preview names the old and the new listing apart.
  await page.getByLabel('Effective date', { exact: true }).fill(daysFromTodayISO(-10));
  await page.getByLabel('New units received', { exact: true }).fill('1');
  await page.getByLabel('For old units', { exact: true }).fill('1');
  const preview = page.getByRole('region', { name: 'Exchange preview' });
  await page.getByRole('button', { name: 'Preview exchange' }).click();
  await expect(preview).toContainText(`10 ${fund} (${symbols[1]}) become 10 ${fund} (${symbols[2]})`);
  // From a differently named holding, the successor keeps the ticker its picker showed.
  const exchangeHolding = page.getByLabel('Holding to exchange', { exact: true });
  await exchangeHolding.selectOption({ label: `Bond holding ${word} · ${bonds}` });
  await expect(exchangeHolding).toHaveValue(`${bondHolding.id}:${bond.commodity_id}`);
  await expect(page.getByLabel('New instrument', { exact: true })).toHaveValue(String(listings[2].commodity_id));
  await page.getByRole('button', { name: 'Preview exchange' }).click();
  await expect(preview).toContainText(`10 ${bonds} become 10 ${fund} (${symbols[2]})`);

  // A position picker that also names the cost currency.
  await page.goto('/app/investments');
  await openInvestmentActivity(page, 'Move between holdings');
  const source = page.getByLabel('Source position', { exact: true });
  const { currencies } = await apiJSON<{ currencies: { id: number; code: string }[] }>(page, 'GET', '/api/v1/currencies');
  const currency = currencies.find(item => item.id === currencyID)!.code;
  await expect(source.locator('option').filter({ hasText: fund })).toHaveText(held.map(label => `${label} · ${currency}`));
  await source.selectOption({ label: `${held[1]} · ${currency}` });
  await expect(source).toHaveValue(`${holdings[1].id}:${listings[1].commodity_id}:${currencyID}`);
  await expectChosen(source, `${held[1]} · ${currency}`);
});

// Two listings of one fund share both name and ticker, so the selects that
// always show the ticker beside the name once offered two identical options
// (#140). Each keeps its own ticker format and adds what tells the pair apart,
// here the code; a phone shows the chosen label in full beneath the select.
test('ticker selects tell two listings of one fund apart on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { csrfToken, currencyID } = await readyForLedger(page);
  const word = distinctWord();
  const openedOn = daysFromTodayISO(-30);
  const fund = `Global Equity ${word}`;
  const ticker = `V${word}`.toUpperCase();
  const codes = [`${ticker}.AS`, `${ticker}.L`];
  const listings: { commodity_id: number }[] = [];
  for (const code of codes) {
    listings.push(await apiJSON<{ commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
      commodity_code: code, instrument_type: 'etf', display_name: fund, symbol: ticker,
      quote_commodity_id: currencyID, trading_commodity_id: currencyID, quantity_scale: 0, price_scale: 2, effective_from: openedOn
    }));
  }
  const tickerFirst = codes.map(code => `${ticker} · ${fund} (${code})`);
  const nameFirst = codes.map(code => `${fund} (${ticker}) (${code})`);
  const expectChoices = async (select: Locator, labels: string[]) => {
    await expect(select.locator('option').filter({ hasText: word })).toHaveText(labels);
    await select.selectOption({ label: labels[1] });
    await expect(select).toHaveValue(String(listings[1].commodity_id));
    const chosen = page.locator(`#${await select.getAttribute('id')}-chosen`);
    await expect(chosen).toHaveText(labels[1]);
    expect(await chosen.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  };

  await page.goto('/app/investments');
  await openInvestmentActivity(page, 'Record payment in lieu');
  await expectChoices(page.getByRole('dialog', { name: 'Payment in lieu of dividend' }).getByLabel('Instrument', { exact: true }), tickerFirst);

  await page.goto('/app/investments');
  await openInvestmentActivity(page, 'Transfer in investments');
  await expectChoices(page.getByLabel('Instrument', { exact: true }), nameFirst);

  // A cash dividend's correction offers every instrument as its payer.
  const cash = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Ticker cash ${word}`, account_class: 'asset', account_kind: 'brokerage_cash',
    default_commodity_id: currencyID, allows_postings: true, opened_on: openedOn, effective_from: openedOn
  });
  const income = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Ticker income ${word}`, account_class: 'income', account_kind: 'income',
    default_commodity_id: currencyID, allows_postings: true, opened_on: openedOn, effective_from: openedOn
  });
  const dividend = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/dividend', csrfToken, {
    transaction_date: daysFromTodayISO(-10), cash_account_id: cash.id, cash_commodity_id: currencyID,
    income_account_id: income.id, amount_value: '5000', amount_scale: 2
  });
  await page.goto(`/app/ledger/transactions?transaction_id=${dividend.id}`);
  await page.getByRole('button', { name: 'Correct dividend…' }).click();
  await expectChoices(page.getByRole('dialog', { name: 'Correct this dividend' }).getByLabel('Paying instrument', { exact: true }), nameFirst);

  await page.goto(`/app/investments/returns?reporting_currency_id=${currencyID}`);
  await expectChoices(page.getByTestId('returns-benchmark-controls').getByRole('combobox', { name: 'Instrument', exact: true }), tickerFirst);
  await expectNoAccessibilityViolations(page, 'returns benchmark namesakes phone');
});
