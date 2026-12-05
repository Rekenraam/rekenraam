import { expect, test, type Page } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

// [#19](https://github.com/Rekenraam/rekenraam/issues/19): a register's account name opens the shared search scoped to accounts,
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

// A small phone (full-screen dialog) and a short landscape screen (the
// centred dialog, taller content than the screen).
for (const viewport of [{ width: 320, height: 568, name: 'a small phone' }, { width: 844, height: 390, name: 'a short landscape screen' }]) {
test(`a typed exact name is drawn first, in view, and takes Enter on ${viewport.name}`, async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = `${Date.now()}${Math.floor(Math.random() * 1000)}`;
  const name = `Rainy ${suffix}`;
  const banks = await Promise.all(['Alpha', 'Beta'].map(label => apiJSON<{ id: number }>(page, 'POST', '/api/v1/institutions',
    csrfToken, { name: `${label} ${suffix}`, kind: 'bank', country_code: 'NL' })));
  // Six longer names at two banks, whose groups sort ahead of the unassigned
  // exact one; browsing order alone would draw it last, below the fold.
  for (let n = 1; n <= 6; n += 1) {
    await apiJSON(page, 'POST', '/api/v1/accounts', csrfToken, {
      name: `${name} ${n}`, account_class: 'asset', account_kind: 'checking',
      default_commodity_id: currencyID, allows_postings: true, institution_id: banks[n % 2]!.id
    });
  }
  const exact = await createCashAccount(page, csrfToken, name, currencyID);
  const from = await createCashAccount(page, csrfToken, `Rainy from ${suffix}`, currencyID);
  await page.setViewportSize(viewport);
  await page.goto(`/app/ledger/accounts/${from.id}/register`);
  await switcher(page).click();
  await combobox(page).fill(name);
  const dialog = searchDialog(page);
  const option = dialog.getByRole('option', { name, exact: true });
  await expect(option).toHaveAttribute('aria-selected', 'true');
  await expect(dialog.getByRole('option').first()).toHaveAccessibleName(name);
  await expect(option).toBeInViewport({ ratio: 1 });

  // Wrapping to the last option scrolls the list; an edit then resets the
  // selection to the first option and scrolls back to it. Only the list
  // scrolls: the dialog stays put and the field stays wholly in view.
  const selected = dialog.locator('[role="option"][aria-selected="true"]');
  const fieldInView = async () => {
    await expect(combobox(page)).toBeInViewport({ ratio: 1 });
    await expect(dialog).toHaveJSProperty('scrollTop', 0);
  };
  await page.keyboard.press('ArrowUp');
  await expect(selected).toHaveId((await dialog.getByRole('option').last().getAttribute('id'))!);
  await expect(selected).toBeInViewport({ ratio: 1 });
  await expect(option).not.toBeInViewport({ ratio: 1 });
  await fieldInView();
  await page.keyboard.press('Backspace');
  await expect(selected).toHaveId((await dialog.getByRole('option').first().getAttribute('id'))!);
  await expect(selected).toBeInViewport({ ratio: 1 });
  await expect(dialog.getByRole('listbox')).toHaveJSProperty('scrollTop', 0);
  await fieldInView();
  await page.keyboard.press('ArrowUp');
  await page.keyboard.type(suffix.at(-1)!);
  await expect(option).toHaveAttribute('aria-selected', 'true');
  await expect(option).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(url => url.pathname === `/app/ledger/accounts/${exact.id}/register`);
});
}

test('the switcher keeps its own query and Show closed, and its long name keeps a whole focus outline at 320px', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = `${Date.now()}${Math.floor(Math.random() * 1000)}`;
  const account = await createCashAccount(page, csrfToken, `A rather long everyday current account name ${suffix}`, currencyID);
  await page.setViewportSize({ width: 320, height: 700 });
  await page.goto(`/app/ledger/accounts/${account.id}/register`);
  await expect(switcher(page)).toBeVisible();
  const showClosed = () => searchDialog(page).getByRole('checkbox', { name: 'Include closed and archived' });

  // An earlier search's query belongs to that search, not to the switcher.
  await page.keyboard.press('Control+k');
  await searchDialog(page).getByRole('button', { name: 'Payees', exact: true }).click();
  await combobox(page).fill(`unrelated ${suffix}`);
  await page.keyboard.press('Escape');
  await expect(searchDialog(page)).toHaveCount(0);
  await switcher(page).click();
  await expect(combobox(page)).toHaveValue('');
  await expect(showClosed()).not.toBeChecked();
  await expect(searchDialog(page).getByRole('option').first()).toBeVisible();

  // Nor do the switcher's query and Show closed outlive it: ordinary search
  // gets its own back.
  await showClosed().check();
  await combobox(page).fill(`switcher ${suffix}`);
  await page.keyboard.press('Escape');
  await expect(switcher(page)).toBeFocused();
  await page.keyboard.press('Control+k');
  await expect(combobox(page)).toHaveValue(`unrelated ${suffix}`);
  await expect(showClosed()).not.toBeChecked();
  // Under its own chip: the query means what it meant before.
  await expect(searchDialog(page).getByRole('button', { name: 'Payees', exact: true })).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Escape');

  // The label truncates; nothing between the button and the header clips
  // the outline drawn outside it.
  await switcher(page).focus();
  const clipped = await switcher(page).evaluate(button => {
    const label = button.querySelector('span')!;
    const clippers: string[] = [];
    for (let node = button.parentElement; node && node.tagName !== 'HEADER'; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (style.overflowX !== 'visible' || style.overflowY !== 'visible') clippers.push(node.tagName);
    }
    return { truncated: label.scrollWidth > label.clientWidth, clippers, pageScroll: document.documentElement.scrollWidth > window.innerWidth };
  });
  expect(clipped).toEqual({ truncated: true, clippers: [], pageScroll: false });
});
