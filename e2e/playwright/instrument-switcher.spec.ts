import { expect, test, type Page } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

// [#19](https://github.com/Rekenraam/rekenraam/issues/19): an instrument's name opens the shared search scoped to instruments,
// browsed held ones first. A pick reopens the instrument's page for the chosen one,
// keeping its lifecycle, text search and date range. The breadcrumb leads
// back to the Instruments tab.

const searchDialog = (page: Page) => page.getByRole('dialog', { name: 'Search', exact: true });
const combobox = (page: Page) => page.getByRole('combobox', { name: 'Search', exact: true });
const switcher = (page: Page) => page.getByRole('heading', { level: 1 }).getByRole('button');

// Search is fuzzy (about one edit per five characters): ten random letters
// keep the desktop and phone cases, which share a worker's book, apart
// (bug class 96).
function fuzzyDistinctWord(): string {
  return Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join('');
}

async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const word = fuzzyDistinctWord();
  const cash = await createCashAccount(page, csrfToken, `Switch cash ${word}`, currencyID);
  const create = async (name: string, symbol: string, bought: boolean) => {
    const instrument = await apiJSON<{ id: number; commodity_id: number }>(page, 'POST', '/api/v1/investments/instruments', csrfToken, {
      commodity_code: symbol, instrument_type: 'stock', display_name: `${name} ${word}`, symbol,
      quote_commodity_id: currencyID, trading_commodity_id: currencyID, quantity_scale: 0, price_scale: 2, effective_from: todayISO()
    });
    if (bought) {
      const holding = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/investments/holding-accounts', csrfToken, {
        instrument_id: instrument.id, name: `${name} holding ${word}`, opened_on: todayISO(), effective_from: todayISO()
      });
      await apiJSON(page, 'POST', '/api/v1/investments/buy', csrfToken, {
        transaction_date: todayISO(), commodity_id: instrument.commodity_id, holding_account_id: holding.id,
        cash_account_id: cash.id, cash_commodity_id: currencyID, quantity_value: '2', quantity_scale: 0,
        cash_amount_value: '2000', cash_amount_scale: 2
      });
    }
    return { ...instrument, name: `${name} ${word}`, symbol };
  };
  // Each symbol its own random word: symbols one letter apart match each other.
  const symbol = () => fuzzyDistinctWord().toUpperCase();
  const current = await create('Switch current', symbol(), true);
  // Held, and a partial match for the not-held instrument's exact name.
  const held = await create('Switch watched plus', symbol(), true);
  const watched = await create('Switch watched', symbol(), false);
  return { word, current, held, watched };
}

for (const viewport of [{ width: 1280, height: 900, name: 'desktop' }, { width: 390, height: 844, name: 'phone' }]) {
  test(`instrument name switches to another instrument, keeping its filters, on ${viewport.name}`, async ({ page }) => {
    const { word, current, held, watched } = await seed(page);
    await page.setViewportSize(viewport);
    await page.goto(`/app/investments/instruments/${current.commodity_id}?status=posted&q=fee&after_date=2026-03-01&before_date=2026-03-31`);

    const crumbs = page.getByRole('navigation', { name: 'Breadcrumb', exact: true }).getByRole('link');
    await expect(crumbs).toHaveText(['Instruments']);
    await expect(crumbs.first()).toHaveAttribute('href', '/app/investments/instruments');
    const button = switcher(page);
    await expect(button).toHaveAccessibleName(`${current.name} (${current.symbol})`);
    await expect(button).toHaveAccessibleDescription('Switch instrument');

    await button.click();
    const dialog = searchDialog(page);
    await expect(combobox(page)).toBeFocused();
    await expect(dialog.getByRole('button', { name: 'Instruments', exact: true })).toHaveAttribute('aria-pressed', 'true');
    if (viewport.name === 'phone') expect((await dialog.boundingBox())!.width).toBe(viewport.width);

    // Held instruments are a group of their own, listed before the rest.
    await combobox(page).fill(word);
    const heldGroup = dialog.getByRole('group', { name: 'Held', exact: true });
    const notHeldGroup = dialog.getByRole('group', { name: 'Not held', exact: true });
    await expect(heldGroup.getByRole('option')).toHaveCount(2);
    await expect(heldGroup.getByRole('option').filter({ hasText: current.name })).toHaveCount(1);
    await expect(heldGroup.getByRole('option').filter({ hasText: held.name })).toHaveCount(1);
    await expect(notHeldGroup.getByRole('option')).toHaveCount(1);
    await expect(notHeldGroup.getByRole('option').filter({ hasText: watched.name })).toHaveCount(1);
    await expectNoAccessibilityViolations(page, `instrument switcher ${viewport.name}`);

    // The symbol finds it too.
    await combobox(page).fill(watched.symbol);
    await expect(dialog.getByRole('option')).toHaveCount(1);
    // Held first is the browse order. A typed query draws its best match
    // first, so Enter takes the exact name even when it is not held
    // (PR 131 review).
    await combobox(page).fill(watched.name);
    await expect(dialog.getByRole('group')).toHaveCount(2);
    await expect(dialog.getByRole('group').first()).toHaveAccessibleName('Not held');
    await expect(dialog.getByRole('option').first()).toContainText(watched.name);
    await expect(heldGroup.getByRole('option').filter({ hasText: held.name })).toHaveCount(1);
    await page.keyboard.press('Enter');

    await expect(dialog).toHaveCount(0);
    await expect(page).toHaveURL(url => url.pathname === `/app/investments/instruments/${watched.commodity_id}`
      && url.search === '?status=posted&q=fee&after_date=2026-03-01&before_date=2026-03-31');
    await expect(page.getByRole('heading', { level: 1, name: `${watched.name} (${watched.symbol})`, exact: true })).toBeVisible();
    await crumbs.first().click();
    await expect(page).toHaveURL(url => url.pathname === '/app/investments/instruments');
  });
}
