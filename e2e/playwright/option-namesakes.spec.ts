import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { test as ownedBookTest } from './support/owned-book';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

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
