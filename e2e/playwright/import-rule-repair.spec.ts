import type { Page } from '@playwright/test';
import { expect, test } from './support/owned-book';
import { apiJSON } from './support/api';
import { readyForLedger } from './support/ledger';

type Rule = {
  id: number;
  name: string;
  enabled: boolean;
  applicable: boolean;
  category_id?: number;
  category_state?: string;
  payee_id?: number;
  payee_state?: string;
  tag_ids: number[];
};

function ruleSaved(page: Page, ruleID: number) {
  return page.waitForResponse((response) =>
    new URL(response.url()).pathname === `/api/v1/import-rules/${ruleID}` && response.request().method() === 'PATCH'
  );
}

// https://github.com/Rekenraam/rekenraam/issues/74: a rule whose category,
// payee or tag was archived says why imports skip it, names each retired
// target, keeps them through an unrelated edit and repairs one at a time.
// Owned book: the rules list is book-wide.
test('import rules name retired targets, keep them on edit and repair them one at a time', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Old hobby', category_type: 'expense' });
  const replacement = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Replacement food', category_type: 'expense' });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Closed shop' });
  const oldTag = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Old project', kind: 'project' });
  const keptTag = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Kept', kind: 'flag' });
  const rule = await apiJSON<Rule>(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Shop rule', priority: 10, match_field: 'payee', contains_text: 'shop',
    category_id: category.id, payee_id: payee.id, tag_ids: [oldTag.id, keptTag.id]
  });
  await apiJSON(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Resting rule', priority: 20, enabled: false, match_field: 'payee', contains_text: 'cafe', category_id: replacement.id
  });
  await apiJSON(page, 'POST', `/api/v1/categories/${category.id}/disable`, csrfToken, {});
  await apiJSON(page, 'POST', `/api/v1/payees/${payee.id}/archive`, csrfToken, {});
  await apiJSON(page, 'POST', `/api/v1/tags/${oldTag.id}/archive`, csrfToken, {});

  await page.goto('/app/ledger/import?view=rules');
  const shopRule = page.getByRole('listitem').filter({ hasText: 'Shop rule' });
  await expect(shopRule.getByText('Category: Old hobby (archived) · Payee: Closed shop (archived) · Tags: Old project (archived), Kept')).toBeVisible();
  await expect(shopRule.getByText('Skipped during imports. No longer usable: Old hobby, Closed shop, Old project.', { exact: false })).toBeVisible();
  // A disabled rule says so in words, and is not reported as skipped.
  const restingRule = page.getByRole('listitem').filter({ hasText: 'Resting rule' });
  await expect(restingRule.getByText('Off', { exact: true })).toBeVisible();
  await expect(restingRule.getByText(/Skipped during imports/)).toHaveCount(0);

  // The editor shows every saved retired target by name, selected.
  await shopRule.getByRole('button', { name: 'Edit', exact: true }).click();
  const categorySelect = page.getByLabel('Set category');
  await expect(categorySelect).toHaveValue(String(category.id));
  await expect(categorySelect.locator('option:checked')).toHaveText('Old hobby (archived)');
  await expect(page.getByRole('group', { name: 'Set payee' }).getByText('Closed shop (archived)', { exact: true })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'Old project (archived)' })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: 'Kept' })).toBeChecked();
  await expect(page.getByText(/imports skip the rule until then/)).toBeVisible();
  // New assignments are offered from eligible records only.
  await expect(categorySelect.locator('option', { hasText: 'Replacement food' })).toHaveCount(1);

  // An unrelated edit keeps every saved reference.
  await page.getByLabel('Name', { exact: true }).fill('Shop rule renamed');
  let saved = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  let body = await (await saved).json() as Rule;
  expect(body).toMatchObject({ name: 'Shop rule renamed', category_id: category.id, payee_id: payee.id, applicable: false });
  expect(body.tag_ids.toSorted()).toEqual([oldTag.id, keptTag.id].toSorted());

  // Removing the retired tag and replacing the category keep the payee and
  // the active tag; the rule is still skipped for its payee alone.
  const renamedRule = page.getByRole('listitem').filter({ hasText: 'Shop rule renamed' });
  await renamedRule.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByRole('checkbox', { name: 'Old project (archived)' }).uncheck();
  await categorySelect.selectOption(String(replacement.id));
  saved = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  body = await (await saved).json() as Rule;
  expect(body).toMatchObject({ category_id: replacement.id, category_state: 'active', payee_id: payee.id, payee_state: 'archived', tag_ids: [keptTag.id], applicable: false });
  await expect(renamedRule.getByText('Skipped during imports. No longer usable: Closed shop.', { exact: false })).toBeVisible();

  // Clearing the last retired target repairs the rule.
  await renamedRule.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByRole('button', { name: 'Clear payee' }).click();
  await expect(page.getByText(/imports skip the rule until then/)).toHaveCount(0);
  saved = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  body = await (await saved).json() as Rule;
  expect(body).toMatchObject({ category_id: replacement.id, tag_ids: [keptTag.id], applicable: true });
  expect(body.payee_id).toBeUndefined();
  await expect(renamedRule.getByText('Category: Replacement food · Tags: Kept')).toBeVisible();
  await expect(renamedRule.getByText(/Skipped during imports/)).toHaveCount(0);
});

test('archiving a payee or category points to the import rule repair view', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Guidance shop' });
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Guidance hobby', category_type: 'expense' });

  await page.goto('/app/ledger/categories');
  await page.getByRole('button', { name: 'Archive Guidance hobby' }).click();
  let dialog = page.getByRole('dialog');
  await expect(dialog.getByText(/Import rules that set this category are skipped/)).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Review import rules' })).toHaveAttribute('href', '/app/ledger/import?view=rules');
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  await page.goto('/app/ledger/payees');
  await page.getByRole('main').getByRole('searchbox', { name: 'Search payees' }).fill('guidance');
  await page.getByRole('button', { name: 'Archive Guidance shop' }).click();
  dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await expect(dialog.getByText(/Import rules that set this payee are skipped/)).toBeVisible();
  await dialog.getByRole('link', { name: 'Review import rules' }).click();
  await expect(page).toHaveURL(/\/app\/ledger\/import\?view=rules$/);
  await expect(page.getByText('Import rules', { exact: true })).toBeVisible();
});

// PR 118 review: the shell refreshed import rules after payee writes only,
// so archiving a tag or category on its own page and returning in the same
// tab left the cached Rules view showing the target as active.
test('a cached Rules view shows a tag and category archived on their own pages', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Cached hobby', category_type: 'expense' });
  const tag = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Cached project', kind: 'project' });
  await apiJSON(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Cached rule', priority: 10, match_field: 'payee', contains_text: 'cached', category_id: category.id, tag_ids: [tag.id]
  });

  await page.goto('/app/ledger/import?view=rules');
  const rule = page.getByRole('listitem').filter({ hasText: 'Cached rule' });
  await expect(rule.getByText('Category: Cached hobby · Tags: Cached project')).toBeVisible();

  // Archive the tag in the same tab; Cancel keeps first focus ahead of the
  // dialog's rules link.
  const ledgerPages = page.getByRole('navigation', { name: 'Ledger pages' });
  await ledgerPages.getByRole('link', { name: 'Categories' }).click();
  await page.getByRole('navigation', { name: 'Category views' }).getByRole('link', { name: 'Tags' }).click();
  const main = page.getByRole('main');
  await main.getByRole('button', { name: 'Archive Cached project' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await expect(dialog.getByRole('link', { name: 'Review import rules' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  await expect(dialog).toHaveCount(0);

  await ledgerPages.getByRole('link', { name: 'Import' }).click();
  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  await expect(rule.getByText('Category: Cached hobby · Tags: Cached project (archived)')).toBeVisible();
  await expect(rule.getByText('Skipped during imports. No longer usable: Cached project.', { exact: false })).toBeVisible();

  // The same for a category archived on the Categories page.
  await ledgerPages.getByRole('link', { name: 'Categories' }).click();
  await main.getByRole('button', { name: 'Archive Cached hobby' }).click();
  await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(async () => (await apiJSON<{ status: string }>(page, 'GET', `/api/v1/categories/${category.id}`)).status).toBe('archived');
  await ledgerPages.getByRole('link', { name: 'Import' }).click();
  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  await expect(rule.getByText('Category: Cached hobby (archived) · Tags: Cached project (archived)')).toBeVisible();
  await expect(rule.getByText('Skipped during imports. No longer usable: Cached hobby, Cached project.', { exact: false })).toBeVisible();
});

// PR 118 review, round 2: a Rules read still in flight when a tag is
// archived answered with the tag as it was. Invalidating left that older
// answer to land and mark the rules fresh, so returning to Rules showed the
// tag active with no skip reason.
test('an older Rules response cannot undo the refresh after an archive', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const tag = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Racing project', kind: 'project' });
  await apiJSON(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Racing rule', priority: 10, match_field: 'payee', contains_text: 'racing', tag_ids: [tag.id]
  });

  // Hold the first Rules read, answered with the rule as it is now.
  let release!: () => void;
  const released = new Promise<void>((resolve) => { release = resolve; });
  let readHeld!: () => void;
  const held = new Promise<void>((resolve) => { readHeld = resolve; });
  let holding = true;
  await page.route('**/api/v1/import-rules', async (route) => {
    if (!holding || route.request().method() !== 'GET') return route.fallback();
    holding = false;
    const response = await route.fetch();
    readHeld();
    await released;
    await route.fulfill({ response }).catch(() => {});
  });

  await page.goto('/app/ledger/import?view=rules');
  await held;
  const ledgerPages = page.getByRole('navigation', { name: 'Ledger pages' });
  await ledgerPages.getByRole('link', { name: 'Categories' }).click();
  await page.getByRole('navigation', { name: 'Category views' }).getByRole('link', { name: 'Tags' }).click();
  await page.getByRole('main').getByRole('button', { name: 'Archive Racing project' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await ledgerPages.getByRole('link', { name: 'Import' }).click();
  await page.getByRole('button', { name: 'Rules and profiles', exact: true }).click();
  release();

  const rule = page.getByRole('listitem').filter({ hasText: 'Racing rule' });
  await expect(rule.getByText('Tags: Racing project (archived)')).toBeVisible();
  await expect(rule.getByText('Skipped during imports. No longer usable: Racing project.', { exact: false })).toBeVisible();
});

// PR 118 review, round 2: while an archive was pending, the dialog's rules
// link still navigated away, so the archive's failure was never shown.
test('the archive guidance link waits for a pending archive and its result', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  await apiJSON(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Pending project', kind: 'project' });
  await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Pending shop' });
  const dialog = page.getByRole('dialog');

  async function archiveHeld(pattern: string, archive: () => Promise<void>) {
    let release!: () => void;
    const released = new Promise<void>((resolve) => { release = resolve; });
    await page.route(pattern, async (route) => {
      await released;
      await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
    }, { times: 1 });
    await archive();
    // While the archive is pending the guidance is not a link to follow.
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    await expect(dialog.getByText('Review import rules')).toBeVisible();
    await expect(dialog.getByRole('link', { name: 'Review import rules' })).toHaveCount(0);
    release();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await expect(dialog.getByRole('link', { name: 'Review import rules' })).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
  }

  await page.goto('/app/ledger/categories');
  await page.getByRole('navigation', { name: 'Category views' }).getByRole('link', { name: 'Tags' }).click();
  await archiveHeld('**/api/v1/tags/*/archive', async () => {
    await page.getByRole('main').getByRole('button', { name: 'Archive Pending project' }).click();
    await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  });

  await page.goto('/app/ledger/payees');
  await page.getByRole('main').getByRole('searchbox', { name: 'Search payees' }).fill('pending');
  await archiveHeld('**/api/v1/payees/*/archive', async () => {
    await page.getByRole('button', { name: 'Archive Pending shop' }).click();
    await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  });
});
