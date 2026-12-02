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
  await expect(dialog.getByText(/Import rules that set this payee are skipped/)).toBeVisible();
  await dialog.getByRole('link', { name: 'Review import rules' }).click();
  await expect(page).toHaveURL(/\/app\/ledger\/import\?view=rules$/);
  await expect(page.getByText('Import rules', { exact: true })).toBeVisible();
});
