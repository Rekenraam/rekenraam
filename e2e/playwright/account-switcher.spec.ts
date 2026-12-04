import { expect, test, type Page } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

// #19: a register's account name opens the shared search scoped to accounts,
// grouped by institution and country. A pick reopens the register for the
// chosen account, keeping the lifecycle and date range; removing the chip
// gives ordinary search, whose results open an account's default page.

const searchDialog = (page: Page) => page.getByRole('dialog', { name: 'Search', exact: true });
const combobox = (page: Page) => page.getByRole('combobox', { name: 'Search', exact: true });
const switcher = (page: Page) => page.getByRole('heading', { level: 1 }).getByRole('button');

async function seed(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = `${Date.now()}${Math.floor(Math.random() * 1000)}`;
  const bank = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/institutions', csrfToken,
    { name: `Switch Bank ${suffix}`, kind: 'bank', country_code: 'NL' });
  const from = await createCashAccount(page, csrfToken, `Switch from ${suffix}`, currencyID);
  const to = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/accounts', csrfToken, {
    name: `Switch to ${suffix}`, account_class: 'asset', account_kind: 'checking',
    default_commodity_id: currencyID, allows_postings: true, institution_id: bank.id
  });
  return { bank, from, to, suffix };
}

for (const viewport of [{ width: 1280, height: 900, name: 'desktop' }, { width: 390, height: 844, name: 'phone' }]) {
  test(`register name switches to another account's register, keeping its dates on ${viewport.name}`, async ({ page }) => {
    const { bank, from, to, suffix } = await seed(page);
    await page.setViewportSize(viewport);
    await page.goto(`/app/ledger/accounts/${from.id}/register?status=voided&after_date=2026-03-01&before_date=2026-03-31`);
    await expect(page.getByRole('heading', { level: 1, name: from.name, exact: true })).toBeVisible();
    const button = switcher(page);
    await expect(button).toHaveAccessibleName(from.name);
    await expect(button).toHaveAccessibleDescription('Switch account');
    await expect(button).toHaveAttribute('aria-haspopup', 'dialog');

    await button.click();
    const dialog = searchDialog(page);
    await expect(dialog).toBeVisible();
    await expect(combobox(page)).toBeFocused();
    await expect(dialog.getByRole('button', { name: 'Accounts', exact: true })).toHaveAttribute('aria-pressed', 'true');
    if (viewport.name === 'phone') {
      const box = (await dialog.boundingBox())!;
      expect(box.width).toBe(viewport.width);
    }

    // The institution's name and its country find the account, in its group.
    // The suffix keeps other specs' Dutch accounts in this worker's book from
    // filling the first results.
    await combobox(page).fill(`Netherlands ${suffix}`);
    const group = dialog.getByRole('group', { name: `${bank.name} Netherlands`, exact: true });
    await expect(group.getByRole('option', { name: to.name })).toBeVisible();
    await combobox(page).fill(bank.name);
    await expect(group.getByRole('option')).toHaveCount(1);
    await expect(dialog.getByRole('option', { name: from.name })).toHaveCount(0);
    await expectNoAccessibilityViolations(page, `account switcher ${viewport.name}`);
    await page.keyboard.press('Enter');

    await expect(dialog).toHaveCount(0);
    await expect(page).toHaveURL(url => url.pathname === `/app/ledger/accounts/${to.id}/register`
      && url.search === '?status=voided&after_date=2026-03-01&before_date=2026-03-31');
    await expect(page.getByRole('heading', { level: 1, name: to.name, exact: true })).toBeVisible();
  });
}

test('removing the Accounts chip gives ordinary search, whose account result opens its plain register', async ({ page }) => {
  const { from, to } = await seed(page);
  await page.setViewportSize({ width: 1280, height: 900 });
  // Like the header button, the switcher never opens search over an open editor.
  await page.goto(`/app/ledger/accounts/${to.id}/register?create=transaction`);
  await expect(page.getByRole('complementary', { name: 'Actions' })).toBeVisible();
  await expect(switcher(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(switcher(page)).toHaveAccessibleDescription('Close the open editor to search');
  await switcher(page).click({ force: true });
  await expect(searchDialog(page)).toHaveCount(0);

  await page.goto(`/app/ledger/accounts/${to.id}/register?after_date=2026-03-01`);
  await switcher(page).focus();
  await page.keyboard.press('Enter');
  const dialog = searchDialog(page);
  await expect(combobox(page)).toBeFocused();
  await dialog.getByRole('button', { name: 'All', exact: true }).click();
  await combobox(page).fill(from.name);
  await dialog.getByRole('group', { name: 'Accounts', exact: true }).getByRole('option', { name: from.name }).click();
  await expect(page).toHaveURL(url => url.pathname === `/app/ledger/accounts/${from.id}/register` && url.search === '');

  // Escape returns focus to the name it opened from.
  await switcher(page).click();
  await expect(searchDialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(searchDialog(page)).toHaveCount(0);
  await expect(switcher(page)).toBeFocused();
});
