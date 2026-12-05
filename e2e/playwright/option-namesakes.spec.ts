import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

// Bug class 97 sweep: an option's text, which is also its accessible name,
// identifies one object. Account names need not be unique, and a category's
// only among its siblings, so transaction entry once offered two identical
// *Fees* categories and two identical *Wallet* accounts, and the pick was a
// guess. Options that read the same now show what tells them apart.

const entryDialog = (page: Page) => page.getByRole('dialog', { name: 'New transaction', exact: true });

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
  await category('Fees', bank.id);
  await category('Fees', brokerage.id);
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

    // Two Fees categories under different parents: each names its parent.
    await entry.getByPlaceholder('Search categories').fill(`Fees ${word}`);
    const options = entry.getByRole('listbox', { name: 'Category', exact: true }).getByRole('option');
    await expect(options).toHaveCount(2);
    await expect(options).toContainText([`Fees ${word} (Bank ${word})`, `Fees ${word} (Brokerage ${word})`]);
    await expectNoAccessibilityViolations(page, `entry namesakes ${viewport.name}`);
  });
}
