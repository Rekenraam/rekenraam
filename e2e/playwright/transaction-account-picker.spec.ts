import { readFileSync } from 'node:fs';
import type { Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { readyForLedger } from './support/ledger';
import { allLocales } from './support/locales';

const institutions = ['Aster', 'Boreal', 'Cedar', 'Dahlia', 'Elm', 'Fir', 'Grove', 'Hazel', 'Iris', 'Juniper', 'Larch', 'Maple']
  .map((name, index) => ({ id: index + 1, name: `${name} Bank`, country_code: ['NL', 'CA', 'AU'][index % 3] }));
const accountID = (index: number) => String(10_000 + index);
const dialog = (page: Page) => page.getByRole('dialog', { name: 'New transaction', exact: true });

async function seedOptions(page: Page) {
  const { currencyID } = await readyForLedger(page);
  const accounts = Array.from({ length: 80 }, (_, index) => ({
    id: Number(accountID(index)),
    name: index < 2 ? 'Everyday checking' : index === 77 ? 'Réserve vacation' : `Savings ${index}`,
    institution_id: institutions[index % institutions.length].id,
    status: 'active',
    account_class: 'asset',
    account_kind: 'checking',
    allows_postings: true,
    default_commodity_id: currencyID,
    metadata: {}
  }));
  await page.route(/\/api\/v1\/accounts(?:\?|$)/, route => route.fulfill({
    json: { accounts: [...accounts,
      { ...accounts[0], id: 20_000, name: 'Closed branch', status: 'closed' },
      { ...accounts[0], id: 20_001, name: 'Investment holding', account_kind: 'security_holding' },
      { ...accounts[0], id: 20_002, name: 'Pocket cash', account_kind: 'cash', institution_id: undefined },
      { ...accounts[0], id: 20_003, name: 'Groceries', account_class: 'expense', account_kind: 'expense', institution_id: undefined },
      { ...accounts[0], id: 20_004, name: 'Salary', account_class: 'income', account_kind: 'income', institution_id: undefined },
      { ...accounts[0], id: 20_005, name: 'Owner contributions', account_class: 'equity', account_kind: 'equity', institution_id: undefined }
    ] }
  }));
  await page.route(/\/api\/v1\/institutions(?:\?|$)/, route => route.fulfill({ json: { institutions } }));
}

function filterButton(entry: Locator, field: string) {
  return entry.getByRole('button', { name: `Filter accounts for ${field}`, exact: true });
}

function filterField(entry: Locator, field: string) {
  return entry.getByRole('searchbox', { name: `Filter accounts for ${field}`, exact: true });
}

async function expectGrouped(select: Locator, split = false) {
  // Chromium flattens groups in the accessibility tree of a closed select.
  await expect(select.locator('optgroup[label*=" · "]')).toHaveCount(12);
  await expect(select.locator('optgroup[label*=" · "] option')).toHaveCount(80);
  await expect(select.locator('optgroup option')).toHaveCount(split ? 84 : 81);
  await expect(select.locator('optgroup[label="No institution"] option')).toHaveText(['Pocket cash']);
  if (split) {
    await expect(select.locator('optgroup[label="Income"] option')).toHaveText(['Salary']);
    await expect(select.locator('optgroup[label="Expenses"] option')).toHaveText(['Groceries']);
    await expect(select.locator('optgroup[label="Equity"] option')).toHaveText(['Owner contributions']);
  }
  await expect(select.locator('optgroup[label="Aster Bank · Netherlands"]')
    .getByRole('option', { name: 'Everyday checking (Aster Bank)', exact: true })).toHaveCount(1);
  await expect(select.locator('optgroup[label="Boreal Bank · Canada"]')
    .getByRole('option', { name: 'Everyday checking (Boreal Bank)', exact: true })).toHaveCount(1);
}

for (const theme of ['light', 'dark']) {
  for (const width of [320, 1280]) {
    test(`all entry account fields group and filter 80 accounts in ${theme} at ${width}px`, async ({ page }) => {
      await seedOptions(page);
      await page.evaluate(value => localStorage.setItem('rekenraam-theme', value), theme);
      await page.setViewportSize({ width, height: 800 });
      await page.goto('/app');
      await page.getByRole('list', { name: 'Shortcuts', exact: true }).getByRole('button', { name: 'New transaction', exact: true }).click();
      const entry = dialog(page);
      const account = entry.getByRole('combobox', { name: 'Account', exact: true });
      await expectGrouped(account);

      const trigger = filterButton(entry, 'Account');
      const search = filterField(entry, 'Account');
      await trigger.focus();
      await trigger.press('Enter');
      await expect(search).toBeFocused();
      await search.fill('oreal');
      await expect(account.locator('optgroup')).toHaveCount(1);
      await expect(entry.getByRole('status').filter({ hasText: /^7 matching choices$/ })).toBeVisible();
      await expectNoAccessibilityViolations(page, `entry account filter ${theme} ${width}`);
      expect(await entry.evaluate(node => node.scrollWidth - node.clientWidth)).toBe(0);
      if (width === 320) {
        // The small-screen journey narrows the native picker by institution.
        await account.selectOption({ label: 'Everyday checking (Boreal Bank)' });
      } else {
        await search.fill('serve vac');
        await expect(account.locator('optgroup option')).toHaveCount(1);
        await expect(entry.getByRole('status').filter({ hasText: /^1 matching choice$/ })).toBeVisible();
        await search.press('Enter');
        await expect(account).toBeFocused();
        await account.press('ArrowDown');
      }
      const selected = accountID(width === 320 ? 1 : 77);
      await expect(account).toHaveValue(selected);
      await expect(search).toHaveCount(0);

      await trigger.click();
      await search.fill('no matching name');
      await expect(entry.getByText('No matching accounts', { exact: true })).toBeVisible();
      await expect(account).toHaveValue(selected);
      await search.press('Escape');
      await expect(trigger).toBeFocused();
      await expect(account).toHaveValue(selected);

      await entry.getByRole('tab', { name: 'Transfer', exact: true }).click();
      for (const field of ['From account', 'To account']) {
        const select = entry.getByRole('combobox', { name: field, exact: true });
        await expectGrouped(select);
        await filterButton(entry, field).click();
        await filterField(entry, field).fill('Canad');
        await expect(select.locator('optgroup[label$=" · Canada"]')).toHaveCount(4);
        await expect(select.locator('optgroup[label$=" · Australia"]')).toHaveCount(field === 'From account' && width === 1280 ? 1 : 0);
        await select.selectOption(accountID(field === 'From account' ? 13 : 1));
      }

      await entry.getByRole('tab', { name: 'Withdrawal', exact: true }).click();
      await entry.getByRole('button', { name: 'Use split entry', exact: true }).click();
      const legs = entry.getByRole('combobox', { name: 'Account', exact: true });
      await expect(legs).toHaveCount(2);
      for (const index of [0, 1]) {
        await expectGrouped(legs.nth(index), true);
        await filterButton(entry, 'Account').nth(index).click();
        await filterField(entry, 'Account').fill('ster Bank');
        await expect(legs.nth(index).locator('optgroup[label="Aster Bank · Netherlands"]')).toHaveCount(1);
        await expect(legs.nth(index).locator('optgroup[label$=" · Australia"]')).toHaveCount(0);
        await legs.nth(index).selectOption(accountID(index * 12));
      }
      await expect(legs.nth(0)).toHaveValue(accountID(0));
      await expect(legs.nth(1)).toHaveValue(accountID(12));

      const secondLeg = legs.nth(1);
      await filterButton(entry, 'Account').nth(1).click();
      await filterField(entry, 'Account').fill('no institution');
      await expect(secondLeg.locator('optgroup[label="No institution"] option')).toHaveText(['Pocket cash']);
      await expect(secondLeg.locator('optgroup[label="Expenses"]')).toHaveCount(0);
      await filterField(entry, 'Account').fill('grocer');
      await secondLeg.selectOption('20003');
      await expect(secondLeg).toHaveValue('20003');
    });
  }
}

for (const locale of allLocales) {
  test(`entry account filter is labelled and matches country names in ${locale}`, async ({ page }) => {
    await seedOptions(page);
    const messages = (domain: string) => JSON.parse(readFileSync(new URL(`../../frontend/messages/${domain}/${locale}.json`, import.meta.url), 'utf8'));
    const app = messages('app');
    const form = messages('settings');
    await page.evaluate(value => localStorage.setItem('PARAGLIDE_LOCALE', value), locale);
    await page.goto('/app');
    await page.getByRole('list', { name: app.home_shortcuts_label, exact: true })
      .getByRole('button', { name: form.transactions_form_create_title, exact: true }).click();
    const label = form.transactions_filter_account_options.replace('{field}', form.transactions_field_account);
    await page.getByRole('button', { name: label, exact: true }).click();
    const search = page.getByRole('searchbox', { name: label, exact: true });
    await expect(search).toHaveAttribute('placeholder', form.transactions_filter_account_placeholder);
    const country = new Intl.DisplayNames(locale, { type: 'region' }).of('CA')!;
    await search.fill(country);
    const group = page.locator(`optgroup[label="Boreal Bank · ${country}"]`);
    await expect(group.getByRole('option', { name: 'Everyday checking (Boreal Bank)', exact: true })).toHaveCount(1);
  });
}

test('a failed institution read leaves account-name search usable and Retry restores the groups', async ({ page }) => {
  await seedOptions(page);
  let unavailable = true;
  await page.route(/\/api\/v1\/institutions(?:\?|$)/, route => unavailable
    ? route.fulfill({ status: 503, json: { error: { code: 'UNAVAILABLE', message: 'Unavailable' } } })
    : route.fallback());
  await page.goto('/app');
  await page.getByRole('list', { name: 'Shortcuts', exact: true }).getByRole('button', { name: 'New transaction', exact: true }).click();
  const entry = dialog(page);
  const account = entry.getByRole('combobox', { name: 'Account', exact: true });
  const error = entry.getByText('Institution details couldn’t be loaded. You can still search by account name.', { exact: true });
  await expect(error).toBeVisible();
  await expect(account.locator('optgroup[label="Unknown institution"]')).toHaveCount(1);
  await expect(account.locator('optgroup[label="Unknown institution"] option')).toHaveCount(80);
  await filterButton(entry, 'Account').click();
  await filterField(entry, 'Account').fill('serve vac');
  await expect(account.locator('optgroup option')).toHaveCount(1);
  await account.selectOption(accountID(77));

  unavailable = false;
  await entry.getByRole('button', { name: 'Retry', exact: true }).click();
  await expectGrouped(account);
  await expect(error).toHaveCount(0);
  await expect(account).toHaveValue(accountID(77));
});
