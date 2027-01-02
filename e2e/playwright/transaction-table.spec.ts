import { expect, test, type Page } from './support/fixtures';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

/**
 * [#296](https://github.com/Rekenraam/rekenraam/issues/296): what the shared
 * transaction table does beyond drawing cells. Keyboard movement between rows,
 * focus that follows a transaction through a refresh, loading further pages
 * and the columns each width shows.
 */

async function seed(page: Page, count: number) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const account = await createCashAccount(page, csrfToken, `Table checking ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Table groceries ${suffix}`, category_type: 'expense'
  });
  const day = todayISO();
  const add = (name: string, needsReview = false) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: day, transaction_kind: 'ordinary', status: 'posted', needs_review: needsReview, description: `${name} ${suffix}`,
    journal_entries: [{ entry_date: day, entry_kind: 'ordinary', postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '-100', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '100', quantity_scale: 2 }
    ] }]
  });
  // The oldest one waits for approval, so a test can refresh the list with a write.
  for (let index = 1; index <= count; index++) await add(`Entry-${index}`, index === 1);
  return { suffix, add, path: `/app/ledger/transactions?account_id=${account.id}` };
}

const rows = (page: Page) => page.locator('[data-table-row]');
const row = (page: Page, text: string) => rows(page).filter({ hasText: text });
const selected = (page: Page) => page.locator('[data-table-row][aria-selected="true"]');
const detail = (page: Page) => page.getByRole('complementary', { name: 'Actions' });

/** Serves the list in pages of `limit`, so a few entries fill several pages. */
async function limitPages(page: Page, limit: number) {
  await page.route('**/api/v1/transactions?*', (route) => {
    const url = new URL(route.request().url());
    url.searchParams.set('limit', String(limit));
    return route.continue({ url: url.toString() });
  });
}

test('arrow keys move between rows and Enter opens the row, not a button inside it', async ({ page }) => {
  const s = await seed(page, 3);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(3);

  // Newest first: Entry-3 is the top row.
  await rows(page).first().focus();
  await page.keyboard.press('ArrowUp');
  await expect(row(page, `Entry-3 ${s.suffix}`)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(row(page, `Entry-2 ${s.suffix}`)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(row(page, `Entry-1 ${s.suffix}`)).toBeFocused();

  // Arrow keys and Enter on a control belong to the control.
  const edit = row(page, `Entry-1 ${s.suffix}`).getByRole('button', { name: 'Edit', exact: true });
  await edit.focus();
  await page.keyboard.press('ArrowUp');
  await expect(edit).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'Edit transaction', exact: true })).toBeVisible();
  await page.goto(s.path);

  await row(page, `Entry-2 ${s.suffix}`).focus();
  await expect(detail(page)).toHaveCount(0);
  await page.keyboard.press('Enter');
  await expect(detail(page)).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Edit transaction', exact: true })).toHaveCount(0);
});

test('focus stays on the same transaction when a refresh puts a new one above it', async ({ page }) => {
  const s = await seed(page, 3);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(3);

  // Approving refreshes the list. Its request waits here, so the refresh comes
  // after the keyboard has moved on to another row.
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route(/\/api\/v1\/transactions\/\d+/, async (route) => {
    if (route.request().method() !== 'GET') await held;
    return route.continue();
  });
  const approve = row(page, `Entry-1 ${s.suffix}`).getByRole('button', { name: 'Approve', exact: true });
  await approve.click();
  await rows(page).first().focus();
  await page.keyboard.press('ArrowDown');
  const focused = row(page, `Entry-2 ${s.suffix}`);
  await expect(focused).toBeFocused();

  await s.add('Entry-4');
  release();
  await expect(rows(page)).toHaveCount(4);
  await expect(approve).toHaveCount(0);
  await expect(rows(page).first()).toContainText(`Entry-4 ${s.suffix}`);
  await expect(focused).toBeFocused();
  // The row announced as selected is the focused one, not its old position.
  await expect(selected(page)).toHaveCount(1);
  await expect(selected(page)).toContainText(`Entry-2 ${s.suffix}`);

  // The next arrow key starts from where the row is now.
  await page.keyboard.press('ArrowUp');
  await expect(row(page, `Entry-3 ${s.suffix}`)).toBeFocused();
});

test('the selected row is the one holding focus, however focus got there', async ({ page }) => {
  const s = await seed(page, 3);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(3);
  const expectSelected = async (name: string) => {
    await expect(selected(page)).toHaveCount(1);
    await expect(selected(page)).toContainText(`${name} ${s.suffix}`);
  };
  await expect(selected(page)).toHaveCount(0);

  await rows(page).first().focus();
  await expectSelected('Entry-3');
  await page.keyboard.press('ArrowDown');
  await expectSelected('Entry-2');

  // Tab leaves the row's last control for the next row; Shift+Tab goes back to
  // that control, whose row is then the selected one.
  const lastControl = row(page, `Entry-2 ${s.suffix}`).getByRole('button').last();
  await lastControl.focus();
  await page.keyboard.press('Tab');
  await expect(row(page, `Entry-1 ${s.suffix}`)).toBeFocused();
  await expectSelected('Entry-1');
  await page.keyboard.press('Shift+Tab');
  await expect(lastControl).toBeFocused();
  await expectSelected('Entry-2');

  await row(page, `Entry-3 ${s.suffix}`).getByRole('cell').first().click();
  await expect(row(page, `Entry-3 ${s.suffix}`)).toBeFocused();
  await expectSelected('Entry-3');
});

test('further pages load on scroll', async ({ page }) => {
  await page.setViewportSize({ width: 1000, height: 400 });
  const s = await seed(page, 24);
  await limitPages(page, 20);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(20);
  await rows(page).last().scrollIntoViewIfNeeded();
  await expect(rows(page)).toHaveCount(24);
  await expect(page.getByRole('button', { name: 'Load more', exact: true })).toHaveCount(0);
});

test('further pages load from the button', async ({ page }) => {
  // Without an observer only the button can ask for the next page.
  await page.addInitScript(() => {
    window.IntersectionObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
      takeRecords() { return []; }
    } as unknown as typeof IntersectionObserver;
  });
  const s = await seed(page, 3);
  await limitPages(page, 2);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(2);
  const more = page.getByRole('button', { name: 'Load more', exact: true });
  await more.click();
  await expect(rows(page)).toHaveCount(3);
  await expect(more).toHaveCount(0);
});

test('narrow screens hide the lower-priority columns', async ({ page }) => {
  const s = await seed(page, 1);
  await page.goto(s.path);
  await expect(rows(page)).toHaveCount(1);
  const always = ['Date', 'Payee', 'Amount'];
  for (const [width, columns] of [
    [390, [...always, 'Actions']],
    [700, [...always, 'Account', 'Actions']],
    [1000, [...always, 'Account', 'Status', 'Actions']]
  ] as const) {
    await page.setViewportSize({ width, height: 844 });
    await expect(page.locator('[data-transaction-table]').getByRole('columnheader')).toHaveText([...columns]);
    await expect(rows(page).first().getByRole('cell')).toHaveCount(columns.length);
  }
});
