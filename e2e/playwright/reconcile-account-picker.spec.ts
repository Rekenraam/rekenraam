import { expect, test, type Page } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, pickReconcileAccount, readyForLedger } from './support/ledger';

// [#19](https://github.com/Rekenraam/rekenraam/issues/19): Reconcile picks its account with the account switcher, the shared
// search scoped to Accounts and grouped by institution, offering only the
// accounts Reconcile can take. A pick reopens Reconcile for that account.

const searchDialog = (page: Page) => page.getByRole('dialog', { name: 'Search', exact: true });
const combobox = (page: Page) => page.getByRole('combobox', { name: 'Search', exact: true });
const picker = (page: Page) => page.locator('#reconcile-account');

async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = `${Date.now()}${Math.floor(Math.random() * 1000)}`;
  const bank = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/institutions', csrfToken,
    { name: `Picker Bank ${suffix}`, kind: 'bank', country_code: 'NL' });
  const account = (name: string, account_class: string, account_kind: string, extra: Record<string, unknown> = {}) =>
    apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/accounts', csrfToken, {
      name, account_class, account_kind, default_commodity_id: currencyID, allows_postings: true, ...extra
    });
  const first = await createCashAccount(page, csrfToken, `Picker first ${suffix}`, currencyID);
  const card = await account(`Picker card ${suffix}`, 'liability', 'credit_card', { institution_id: bank.id });
  // Neither is reconcilable: a group account that takes no postings, and a
  // closed one.
  await account(`Picker group ${suffix}`, 'asset', 'checking', { allows_postings: false });
  const closed = await createCashAccount(page, csrfToken, `Picker closed ${suffix}`, currencyID);
  await apiJSON(page, 'POST', `/api/v1/accounts/${closed.id}/close`, csrfToken, { closed_on: todayISO() });
  return { bank, first, card, suffix, currencyID };
}

for (const viewport of [{ width: 1280, height: 900, name: 'desktop' }, { width: 390, height: 844, name: 'phone' }]) {
  test(`Reconcile's account picker offers only reconcilable accounts, grouped by institution, on ${viewport.name}`, async ({ page }) => {
    const { bank, first, card, suffix } = await seed(page);
    await page.setViewportSize(viewport);
    await page.goto('/app/ledger/reconcile');
    await expect(picker(page)).toHaveAccessibleName('Account Choose an account');
    await expect(picker(page)).toHaveAttribute('aria-haspopup', 'dialog');

    await picker(page).click();
    const dialog = searchDialog(page);
    await expect(combobox(page)).toBeFocused();
    await expect(dialog.getByRole('button', { name: 'Accounts', exact: true })).toHaveAttribute('aria-pressed', 'true');
    if (viewport.name === 'phone') expect((await dialog.boundingBox())!.width).toBe(viewport.width);

    await combobox(page).fill(`Picker ${suffix}`);
    await expect(dialog.getByRole('option')).toHaveCount(2);
    await expect(dialog.getByRole('group', { name: `${bank.name} Netherlands`, exact: true }).getByRole('option', { name: card.name })).toBeVisible();
    await expect(dialog.getByRole('option', { name: first.name })).toBeVisible();
    // Show closed adds nothing Reconcile cannot take.
    await dialog.getByLabel('Include closed and archived').check();
    await expect(dialog.getByRole('option')).toHaveCount(2);
    await expectNoAccessibilityViolations(page, `reconcile account picker ${viewport.name}`);

    await dialog.getByRole('option', { name: card.name }).click();
    await expect(dialog).toHaveCount(0);
    await expect(picker(page)).toBeFocused();
    await expect(page).toHaveURL(url => url.pathname === '/app/ledger/reconcile' && url.search === `?account=${card.id}`);
    await expect(picker(page)).toHaveAccessibleName(`Account ${card.name}`);
    // The form follows the account: a liability's balance help.
    await expect(page.getByText('Enter a positive amount if you owe money', { exact: false })).toBeVisible();

    // Another account clears the typed ending balance and keeps the closing
    // date (#146): its currency or sign rule may differ, its statement date
    // often does not.
    await page.getByLabel('Statement closing date').fill('2026-03-31');
    await page.getByLabel('Statement ending balance').fill('1234.56');
    await picker(page).click();
    await combobox(page).fill(first.name);
    await dialog.getByRole('option', { name: first.name }).click();
    await expect(page).toHaveURL(url => url.search === `?account=${first.id}`);
    await expect(page.getByLabel('Statement ending balance')).toHaveValue('');
    await expect(page.getByLabel('Statement closing date')).toHaveValue('2026-03-31');
    await expect(page.getByRole('button', { name: 'Start reconciling' })).toBeDisabled();
  });
}

test('a Reconcile pick replaces its history entry, and removing the chip gives ordinary search', async ({ page }) => {
  const { first, card } = await seed(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/app/ledger/reconcile?account=${first.id}`);
  await expect(picker(page)).toContainText(first.name);
  const entries = await page.evaluate(() => history.length);

  // The keyboard way: focus, Enter, type, Enter.
  await picker(page).focus();
  await page.keyboard.press('Enter');
  await combobox(page).fill(card.name);
  // Enter takes the active option: wait until the catalog has drawn the card.
  await expect(searchDialog(page).getByRole('option', { name: card.name })).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(url => url.search === `?account=${card.id}`);
  await expect(picker(page)).toContainText(card.name);
  await expect(picker(page)).toBeFocused();
  // A field's value is not a visit: Back never reopens the earlier account
  // beside a session started for this one.
  expect(await page.evaluate(() => history.length)).toBe(entries);

  // Without the chip the filter is gone and a result opens its own page.
  await picker(page).click();
  const dialog = searchDialog(page);
  await dialog.getByRole('button', { name: 'All', exact: true }).click();
  await combobox(page).fill(first.name);
  await dialog.getByRole('group', { name: 'Accounts', exact: true }).getByRole('option', { name: first.name }).click();
  await expect(page).toHaveURL(url => url.pathname === `/app/ledger/accounts/${first.id}/register`);
});

test('Back and Forward over Reconcile entries keep the URL on the session shown (PR 147 review)', async ({ page }) => {
  const { first, card, currencyID } = await seed(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  // Two Reconcile entries in history: the first account's, then the tab's,
  // where the picker names the card in place of the bare URL.
  await page.goto(`/app/ledger/reconcile?account=${first.id}`);
  await expect(picker(page)).toContainText(first.name);
  await page.getByRole('link', { name: 'Reconcile', exact: true }).click();
  await expect(page).toHaveURL(url => url.search === '');
  await pickReconcileAccount(page, card.name);
  await expect(page).toHaveURL(url => url.search === `?account=${card.id}`);

  // Back to the first account, where a session starts.
  await page.goBack();
  await expect(page).toHaveURL(url => url.search === `?account=${first.id}`);
  await expect(picker(page)).toContainText(first.name);
  await page.getByLabel('Statement closing date').fill(todayISO());
  await page.getByLabel('Statement ending balance').fill('0.00');
  await page.getByRole('button', { name: 'Start reconciling' }).click();
  const session = page.getByRole('heading', { name: 'Clear postings', exact: true });
  await expect(session).toBeVisible();
  const sessionSearch = `?account=${first.id}&commodity=${currencyID}`;
  await expect(page).toHaveURL(url => url.search === sessionSearch);

  // Forward reaches the card's entry: the session stays, and so does its URL.
  await page.goForward();
  await expect(page).toHaveURL(url => url.pathname === '/app/ledger/reconcile' && url.search === sessionSearch);
  await expect(session).toBeVisible();
  await expect(page.getByText(card.name)).toHaveCount(0);
  // Back again lands on the first account's entry, still this session.
  await page.goBack();
  await expect(page).toHaveURL(url => url.search === sessionSearch);
  await expect(session).toBeVisible();
});

test('a session arriving while the owner leaves Reconcile lets that navigation finish (PR 147 review)', async ({ page }) => {
  const { first } = await seed(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/app/ledger/reconcile?account=${first.id}`);
  await expect(picker(page)).toContainText(first.name);

  // Hold the Start response, then the code the Transactions page loads, so
  // the session is shown while the navigation away is still in flight.
  const startArrived = Promise.withResolvers<void>();
  const releaseStart = Promise.withResolvers<void>();
  await page.route(`**/api/v1/accounts/${first.id}/reconciliations/start`, async (route) => {
    startArrived.resolve();
    await releaseStart.promise;
    await route.continue();
  });
  let holdCode = false;
  const codeArrived = Promise.withResolvers<void>();
  const releaseCode = Promise.withResolvers<void>();
  await page.route('**/_app/immutable/**', async (route) => {
    if (!holdCode) return route.continue();
    codeArrived.resolve();
    await releaseCode.promise;
    await route.continue();
  });

  try {
    await page.getByLabel('Statement closing date').fill(todayISO());
    await page.getByLabel('Statement ending balance').fill('0.00');
    await page.getByRole('button', { name: 'Start reconciling' }).click();
    await startArrived.promise;
    holdCode = true;
    await page.getByRole('link', { name: /^Transactions\b/ }).first().click();
    await codeArrived.promise;

    releaseStart.resolve();
    await expect(page.getByRole('heading', { name: 'Clear postings', exact: true })).toBeVisible();
    releaseCode.resolve();
    await expect(page).toHaveURL(url => url.pathname === '/app/ledger/transactions');
  } finally {
    releaseStart.resolve();
    releaseCode.resolve();
    await page.unrouteAll({ behavior: 'wait' });
  }
});
