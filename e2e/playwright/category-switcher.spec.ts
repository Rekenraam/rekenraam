import { expect, test, type Page } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { readyForLedger } from './support/ledger';

// [#19](https://github.com/Rekenraam/rekenraam/issues/19): a category's name opens the shared search scoped to categories, listed
// as a tree under their type. A pick reopens the category's page for the
// chosen one, keeping its lifecycle, text search and date range. Breadcrumbs
// follow the hierarchy (Categories › Housing › Energy).

const searchDialog = (page: Page) => page.getByRole('dialog', { name: 'Search', exact: true });
const combobox = (page: Page) => page.getByRole('combobox', { name: 'Search', exact: true });
const switcher = (page: Page) => page.getByRole('heading', { level: 1 }).getByRole('button');

// Search is fuzzy (about one edit per five characters), so two numeric
// suffixes one digit apart match each other and the desktop and phone cases,
// which share a worker's book, would find each other's categories. Ten random
// letters stay apart under that tolerance (review round 1, PR #126).
function fuzzyDistinctWord(): string {
  return Array.from({ length: 10 }, () => String.fromCharCode(97 + Math.floor(Math.random() * 26))).join('');
}

async function seed(page: Page) {
  const { csrfToken } = await readyForLedger(page);
  const suffix = fuzzyDistinctWord();
  const create = (name: string, parent?: number) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `${name} ${suffix}`, category_type: 'expense', allows_postings: parent !== undefined,
    ...(parent ? { parent_category_id: parent } : {})
  });
  const housing = await create('Switch housing');
  const energy = await create('Switch energy', housing.id);
  const gas = await create('Switch gas', energy.id);
  const rent = await create('Switch rent', housing.id);
  return { suffix, housing, energy, gas, rent };
}

for (const viewport of [{ width: 1280, height: 900, name: 'desktop' }, { width: 390, height: 844, name: 'phone' }]) {
  test(`category name switches to another category, keeping its filters, on ${viewport.name}`, async ({ page }) => {
    const { suffix, housing, energy, gas, rent } = await seed(page);
    await page.setViewportSize(viewport);
    await page.goto(`/app/ledger/categories/${gas.id}?status=posted&q=meter&after_date=2026-03-01&before_date=2026-03-31`);

    const crumbs = page.getByRole('navigation', { name: 'Breadcrumb', exact: true }).getByRole('link');
    await expect(crumbs).toHaveText(['Categories', `Switch housing ${suffix}`, `Switch energy ${suffix}`]);
    await expect(crumbs.nth(2)).toHaveAttribute('href', `/app/ledger/categories/${energy.id}`);
    const button = switcher(page);
    await expect(button).toHaveAccessibleName(`Switch gas ${suffix}`);
    await expect(button).toHaveAccessibleDescription('Switch category');

    await button.click();
    const dialog = searchDialog(page);
    await expect(combobox(page)).toBeFocused();
    await expect(dialog.getByRole('button', { name: 'Categories', exact: true })).toHaveAttribute('aria-pressed', 'true');
    if (viewport.name === 'phone') expect((await dialog.boundingBox())!.width).toBe(viewport.width);

    // The parent's name finds its subtree, each nested option naming its
    // path; the exact name ranks first.
    await combobox(page).fill(`Switch housing ${suffix}`);
    const expense = dialog.getByRole('group', { name: 'Expenses', exact: true });
    await expect(expense.getByRole('option')).toHaveCount(4);
    await expect(expense.getByRole('option').first()).toHaveAccessibleName(`Switch housing ${suffix}`);
    for (const name of [`Switch energy ${suffix} Switch housing ${suffix}`, `Switch rent ${suffix} Switch housing ${suffix}`,
      `Switch gas ${suffix} Switch housing ${suffix} › Switch energy ${suffix}`]) {
      await expect(expense.getByRole('option', { name, exact: true })).toBeVisible();
    }
    await expectNoAccessibilityViolations(page, `category switcher ${viewport.name}`);
    await combobox(page).fill(`Switch rent ${suffix}`);
    await expect(expense.getByRole('option')).toHaveCount(1);
    await page.keyboard.press('Enter');

    await expect(dialog).toHaveCount(0);
    await expect(page).toHaveURL(url => url.pathname === `/app/ledger/categories/${rent.id}`
      && url.search === '?status=posted&q=meter&after_date=2026-03-01&before_date=2026-03-31');
    await expect(page.getByRole('heading', { level: 1, name: `Switch rent ${suffix}`, exact: true })).toBeVisible();
    await expect(crumbs).toHaveText(['Categories', `Switch housing ${suffix}`]);
    await crumbs.nth(1).click();
    await expect(page).toHaveURL(url => url.pathname === `/app/ledger/categories/${housing.id}`);
    await expect(crumbs).toHaveText(['Categories']);
  });
}


// Review round 1 (PR #126): an owner-named ancestor without spaces must wrap
// inside the page column, never widen a 320px page.
test('a long unbroken ancestor name wraps in the breadcrumbs on a small phone', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const long = `Housing${fuzzyDistinctWord()}${'x'.repeat(140)}`;
  const parent = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken,
    { name: long, category_type: 'expense', allows_postings: false });
  const child = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken,
    { name: `Child ${fuzzyDistinctWord()}`, category_type: 'expense', parent_category_id: parent.id });
  await page.setViewportSize({ width: 320, height: 640 });
  await page.goto(`/app/ledger/categories/${child.id}`);
  const crumb = page.getByRole('navigation', { name: 'Breadcrumb', exact: true }).getByRole('link', { name: long, exact: true });
  await expect(crumb).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  expect((await crumb.boundingBox())!.width).toBeLessThanOrEqual(320);
});
