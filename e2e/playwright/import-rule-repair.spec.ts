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
  tag_ids: number[];
};

function ruleSaved(page: Page, ruleID: number) {
  return page.waitForResponse((response) =>
    new URL(response.url()).pathname === `/api/v1/import-rules/${ruleID}` && response.request().method() === 'PATCH'
  );
}

// https://github.com/Rekenraam/rekenraam/issues/74: a rule whose category
// or tag was archived says why imports skip it, names each retired
// target, keeps them through an unrelated edit and repairs one at a time.
// Owned book: the rules list is book-wide.
test('import rules name retired targets, keep them on edit and repair them one at a time', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Old hobby', category_type: 'expense' });
  const replacement = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Replacement food', category_type: 'expense' });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Corner shop' });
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
  await apiJSON(page, 'POST', `/api/v1/tags/${oldTag.id}/archive`, csrfToken, {});

  await page.goto('/app/ledger/import?view=rules');
  const shopRule = page.getByRole('listitem').filter({ hasText: 'Shop rule' });
  await expect(shopRule.getByText('Category: Old hobby (archived) · Payee: Corner shop · Tags: Old project (archived), Kept')).toBeVisible();
  await expect(shopRule.getByText('Skipped during imports. No longer usable: Old hobby, Old project.', { exact: false })).toBeVisible();
  // A disabled rule says so in words, and is not reported as skipped.
  const restingRule = page.getByRole('listitem').filter({ hasText: 'Resting rule' });
  await expect(restingRule.getByText('Off', { exact: true })).toBeVisible();
  await expect(restingRule.getByText(/Skipped during imports/)).toHaveCount(0);

  // The editor shows every saved retired target by name, selected.
  await shopRule.getByRole('button', { name: 'Edit', exact: true }).click();
  const categorySelect = page.getByLabel('Set category');
  await expect(categorySelect).toHaveValue(String(category.id));
  await expect(categorySelect.locator('option:checked')).toHaveText('Old hobby (archived)');
  await expect(page.getByRole('group', { name: 'Set payee' }).getByText('Corner shop', { exact: true })).toBeVisible();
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

  // Removing the retired tag keeps the payee, the category and the active
  // tag; the rule is still skipped for its category alone.
  const renamedRule = page.getByRole('listitem').filter({ hasText: 'Shop rule renamed' });
  await renamedRule.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByRole('checkbox', { name: 'Old project (archived)' }).uncheck();
  saved = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  body = await (await saved).json() as Rule;
  expect(body).toMatchObject({ category_id: category.id, category_state: 'archived', payee_id: payee.id, tag_ids: [keptTag.id], applicable: false });
  await expect(renamedRule.getByText('Skipped during imports. No longer usable: Old hobby.', { exact: false })).toBeVisible();

  // Replacing the last retired target repairs the rule, and Clear payee
  // removes a payee the rule no longer needs.
  await renamedRule.getByRole('button', { name: 'Edit', exact: true }).click();
  await page.getByRole('button', { name: 'Clear payee' }).click();
  await expect(page.getByText(/imports skip the rule until then/)).toBeVisible();
  await categorySelect.selectOption(String(replacement.id));
  await expect(page.getByText(/imports skip the rule until then/)).toHaveCount(0);
  saved = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  body = await (await saved).json() as Rule;
  expect(body).toMatchObject({ category_id: replacement.id, tag_ids: [keptTag.id], applicable: true });
  expect(body.payee_id).toBeUndefined();
  await expect(renamedRule.getByText('Category: Replacement food · Tags: Kept')).toBeVisible();
  await expect(renamedRule.getByText(/Skipped during imports/)).toHaveCount(0);
});

test('archiving a category or tag points to the import rule repair view', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  await apiJSON(page, 'POST', '/api/v1/tags', csrfToken, { name: 'Guidance project', kind: 'project' });
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Guidance hobby', category_type: 'expense' });

  await page.goto('/app/ledger/categories');
  await page.getByRole('button', { name: 'Archive Guidance hobby' }).click();
  let dialog = page.getByRole('dialog');
  await expect(dialog.getByText(/Import rules that set this category are skipped/)).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Review import rules' })).toHaveAttribute('href', '/app/ledger/import?view=rules');
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  await page.goto('/app/ledger/categories?view=tags');
  await page.getByRole('main').getByRole('button', { name: 'Archive Guidance project' }).click();
  dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await expect(dialog.getByText(/Import rules that use it are skipped/)).toBeVisible();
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
  const dialog = page.getByRole('dialog');

  let release!: () => void;
  const released = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/v1/tags/*/archive', async (route) => {
    await released;
    await route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'Try again' } } });
  }, { times: 1 });
  await page.goto('/app/ledger/categories');
  await page.getByRole('navigation', { name: 'Category views' }).getByRole('link', { name: 'Tags' }).click();
  await page.getByRole('main').getByRole('button', { name: 'Archive Pending project' }).click();
  await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  // While the archive is pending the guidance is not a link to follow.
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  await expect(dialog.getByText('Review import rules')).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Review import rules' })).toHaveCount(0);
  release();
  await expect(dialog.getByRole('alert')).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Review import rules' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);
});

// https://github.com/Rekenraam/rekenraam/issues/117: a form opened before
// another tab changed the rule restated every field of its older copy and
// silently put them back.
test('an edit opened before another change is refused, kept and can restart from the current rule', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Groceries here', category_type: 'expense' });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: 'Corner shop' });
  const rule = await apiJSON<Rule>(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Shared rule', priority: 10, match_field: 'payee', contains_text: 'shop', category_id: category.id, payee_id: payee.id
  });
  const stored = async () =>
    (await apiJSON<{ rules: Rule[] }>(page, 'GET', '/api/v1/import-rules')).rules.find((candidate) => candidate.id === rule.id);

  const other = await page.context().newPage();
  for (const tab of [page, other]) {
    await tab.goto('/app/ledger/import?view=rules');
    await tab.getByRole('listitem').filter({ hasText: 'Shared rule' }).getByRole('button', { name: 'Edit', exact: true }).click();
  }
  await other.getByRole('button', { name: 'Clear payee' }).click();
  await other.getByLabel('Priority').fill('30');
  await other.getByRole('button', { name: 'Save rule' }).click();
  await expect(other.getByText('Import rule saved.')).toBeVisible();
  const afterOther = await stored();
  expect(afterOther).toMatchObject({ name: 'Shared rule', priority: 30 });

  // The older form still holds the payee. Its save is refused, writes
  // nothing and keeps what was typed.
  const name = page.getByLabel('Name', { exact: true });
  await name.fill('Shared rule renamed');
  const refused = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  expect((await refused).status()).toBe(409);
  await expect(page.getByRole('alert').getByText(/This rule has changed since you opened it/)).toBeVisible();
  await expect(name).toHaveValue('Shared rule renamed');
  expect(await stored()).toEqual(afterOther);

  // Saving again cannot push the older copy through either.
  const refusedAgain = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  expect((await refusedAgain).status()).toBe(409);

  await page.getByRole('button', { name: 'Load the current rule' }).click();
  await expect(name).toHaveValue('Shared rule');
  await expect(name).toBeFocused();
  await expect(page.getByLabel('Priority')).toHaveValue('30');
  await expect(page.getByRole('button', { name: 'Clear payee' })).toHaveCount(0);
  await expect(page.getByText(/This rule has changed since you opened it/)).toHaveCount(0);
  await name.fill('Shared rule renamed');
  const accepted = ruleSaved(page, rule.id);
  await page.getByRole('button', { name: 'Save rule' }).click();
  expect((await accepted).status()).toBe(200);
  await expect(page.getByText('Import rule saved.')).toBeVisible();
  const renamed = await stored();
  expect(renamed).toMatchObject({ name: 'Shared rule renamed', priority: 30, category_id: category.id });
  expect(renamed?.payee_id).toBeUndefined();

  // A rule deleted meanwhile says so, and there is nothing to load.
  await page.getByRole('listitem').filter({ hasText: 'Shared rule renamed' }).getByRole('button', { name: 'Edit', exact: true }).click();
  await apiJSON(page, 'DELETE', `/api/v1/import-rules/${rule.id}`, csrfToken, undefined, [204]);
  await page.getByRole('button', { name: 'Save rule' }).click();
  await expect(page.getByRole('alert').getByText(/This rule no longer exists/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Load the current rule' })).toHaveCount(0);
});

async function openRuleEditor(page: Page, csrfToken: string, name: string) {
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, { name: `${name} category`, category_type: 'expense' });
  const rule = await apiJSON<Rule>(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name, priority: 10, match_field: 'payee', contains_text: 'shop', category_id: category.id
  });
  await page.goto('/app/ledger/import?view=rules');
  await page.getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Edit', exact: true }).click();
  return rule;
}

/** Lets the next save of the rule reach the server, then drops its answer. */
async function loseNextAnswer(page: Page, ruleID: number) {
  await page.route(`**/api/v1/import-rules/${ruleID}`, async (route) => {
    expect((await route.fetch()).status()).toBe(200);
    await route.abort();
  }, { times: 1 });
}

// PR 220 review: a save that was applied but whose answer was lost made the
// form's own change look like someone else's.
test('a rule save repeated after a lost answer is not reported as a conflict', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const rule = await openRuleEditor(page, csrfToken, 'Lost answer');
  const stored = async () =>
    (await apiJSON<{ rules: Rule[] }>(page, 'GET', '/api/v1/import-rules')).rules.find((candidate) => candidate.id === rule.id);
  const name = page.getByLabel('Name', { exact: true });
  const save = page.getByRole('button', { name: 'Save rule' });
  const lost = page.getByRole('alert').getByText(/server could not be reached/);
  const conflict = page.getByText(/This rule has changed since you opened it/);

  // The same save again: it was already applied.
  await name.fill('Lost once');
  await loseNextAnswer(page, rule.id);
  await save.click();
  await expect(lost).toBeVisible();
  await save.click();
  await expect(page.getByText('Import rule saved.')).toBeVisible();
  await expect(name).toHaveCount(0);
  expect(await stored()).toMatchObject({ name: 'Lost once' });

  // Changed further before saving again: it goes on from the applied save.
  await page.getByRole('listitem').filter({ hasText: 'Lost once' }).getByRole('button', { name: 'Edit', exact: true }).click();
  await name.fill('Lost twice');
  await loseNextAnswer(page, rule.id);
  await save.click();
  await expect(lost).toBeVisible();
  await name.fill('Lost and changed');
  await save.click();
  await expect(page.getByText('Import rule saved.')).toBeVisible();
  expect(await stored()).toMatchObject({ name: 'Lost and changed' });

  // Someone else's change after the lost save is still a conflict.
  await page.getByRole('listitem').filter({ hasText: 'Lost and changed' }).getByRole('button', { name: 'Edit', exact: true }).click();
  await name.fill('Lost again');
  await loseNextAnswer(page, rule.id);
  await save.click();
  await expect(lost).toBeVisible();
  await apiJSON(page, 'PATCH', `/api/v1/import-rules/${rule.id}`, csrfToken, { priority: 77 });
  await save.click();
  await expect(conflict).toBeVisible();
  await expect(name).toHaveValue('Lost again');
  expect(await stored()).toMatchObject({ priority: 77 });
});

// PR 220 review: loading the current rule waited for the connection with
// every control disabled, and lost focus when the rule was gone.
test('loading the current rule fails at once offline and keeps focus when the rule is gone', async ({ page, context }) => {
  const { csrfToken } = await readyForLedger(page);
  const rule = await openRuleEditor(page, csrfToken, 'Offline rule');
  await apiJSON(page, 'PATCH', `/api/v1/import-rules/${rule.id}`, csrfToken, { priority: 30 });
  await page.getByRole('button', { name: 'Save rule' }).click();
  const load = page.getByRole('button', { name: 'Load the current rule' });
  await expect(load).toBeVisible();

  const cancel = page.getByRole('button', { name: 'Cancel', exact: true });
  await context.setOffline(true);
  await load.click();
  await expect(page.getByRole('alert').getByText(/server could not be reached/)).toBeVisible();
  await expect(load).toBeVisible();
  await expect(cancel).toBeEnabled();
  await context.setOffline(false);

  await apiJSON(page, 'DELETE', `/api/v1/import-rules/${rule.id}`, csrfToken, undefined, [204]);
  await load.click();
  await expect(page.getByRole('alert').getByText(/This rule no longer exists/)).toBeVisible();
  await expect(cancel).toBeFocused();
});

// PR 220 review: a new rule can take a deleted rule's ID. Loading it as "the
// current rule" would let the next save overwrite an unrelated rule.
test('loading the current rule never opens another rule that took its ID', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const rule = await openRuleEditor(page, csrfToken, 'Replaced rule');
  await apiJSON(page, 'DELETE', `/api/v1/import-rules/${rule.id}`, csrfToken, undefined, [204]);
  const other = await apiJSON<Rule>(page, 'POST', '/api/v1/import-rules', csrfToken, {
    name: 'Unrelated rule', priority: 10, match_field: 'payee', contains_text: 'cafe', category_id: rule.category_id
  });
  expect(other.id).toBe(rule.id);

  await page.getByRole('button', { name: 'Save rule' }).click();
  await page.getByRole('button', { name: 'Load the current rule' }).click();
  await expect(page.getByRole('alert').getByText(/This rule no longer exists/)).toBeVisible();
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('Replaced rule');
  await page.getByRole('button', { name: 'Save rule' }).click();
  await expect(page.getByRole('button', { name: 'Load the current rule' })).toBeVisible();
  const { rules } = await apiJSON<{ rules: Rule[] }>(page, 'GET', '/api/v1/import-rules');
  expect(rules.map((stored) => stored.name)).toEqual(['Unrelated rule']);
});

// PR 220 review: a refresh that listed the new rule before its own answer
// arrived put it in the list twice, which replaced the app with an error page.
test('a new rule already listed by a refresh is not added twice', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const old = await openRuleEditor(page, csrfToken, 'Old rule');
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('button', { name: 'Add rule' }).click();
  await page.getByLabel('Name', { exact: true }).fill('New rule');
  await page.getByLabel('Contains').fill('cafe');
  await page.getByLabel('Set category').selectOption(String(old.category_id));

  let committed = () => {};
  const created = new Promise<void>((resolve) => { committed = resolve; });
  let release = () => {};
  const released = new Promise<void>((resolve) => { release = resolve; });
  await page.route('**/api/v1/import-rules', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const response = await route.fetch();
    committed();
    await released;
    await route.fulfill({ response });
  });
  await page.getByRole('button', { name: 'Save rule' }).click();
  await created;
  const oldRow = page.getByRole('listitem').filter({ hasText: 'Old rule' });
  await oldRow.getByRole('button', { name: 'Delete' }).click();
  await oldRow.getByRole('button', { name: 'Confirm delete' }).click();
  const newRow = page.getByRole('listitem').filter({ hasText: 'New rule' });
  await expect(newRow).toHaveCount(1);
  release();
  await expect(page.getByText('Import rule saved.')).toBeVisible();
  await expect(newRow).toHaveCount(1);
});

// PR 220 review: a save that could not reach the server also failed the
// refresh after it, which removed the loaded rules with no way back.
test('rules stay listed when a refresh fails, and Try again brings them up to date', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const rule = await openRuleEditor(page, csrfToken, 'Kept rule');
  const row = page.getByRole('listitem').filter({ hasText: 'Kept rule' });
  const stale = page.getByText('This list could not be refreshed, so it may be out of date.');
  await page.route(/\/api\/v1\/import-rules/, (route) => route.abort());
  await page.getByRole('button', { name: 'Save rule' }).click();
  await expect(stale).toBeVisible();
  await expect(row).toBeVisible();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(row).toBeVisible();

  await page.unroute(/\/api\/v1\/import-rules/);
  await apiJSON(page, 'PATCH', `/api/v1/import-rules/${rule.id}`, csrfToken, { name: 'Kept rule, renamed' });
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(row).toContainText('Kept rule, renamed');
  await expect(stale).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Add rule' })).toBeFocused();
});
