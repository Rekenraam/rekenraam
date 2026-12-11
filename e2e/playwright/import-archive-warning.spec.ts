import { expect, test } from './support/owned-book';
import { apiJSON, ownerToday } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

test('a tag archive warns about an open QIF row and leaves it reviewable after commit fails', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { csrfToken, currencyID } = await readyForLedger(page);
  const account = await createCashAccount(page, csrfToken, 'Warning bank', currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: 'Warning category', category_type: 'expense'
  });
  const tag = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/tags', csrfToken, {
    name: 'Pending project', kind: 'project'
  });
  const today = await ownerToday(page);
  const batch = await page.evaluate(async ({ csrfToken, today }) => {
    const [year, month, day] = today.split('-');
    const form = new FormData();
    form.set('file', new File([`!Type:Bank\nD${month}/${day}/${year}\nT-12.34\nPWarning payee\n^\n`], 'warning.qif'));
    const res = await fetch('/api/v1/imports', { method: 'POST', headers: { 'X-CSRF-Token': csrfToken }, body: form });
    if (!res.ok) throw new Error(await res.text());
    return res.json() as Promise<{ batch: { id: number }; rows: Array<{ id: number }> }>;
  }, { csrfToken, today });
  expect(batch.rows).toHaveLength(1);
  await apiJSON(page, 'PATCH', `/api/v1/imports/${batch.batch.id}`, csrfToken, {
    row_resolutions: [{
      row_id: batch.rows[0].id,
      resolution: JSON.stringify({ account_id: account.id, commodity_id: currencyID, category_id: category.id, tag_ids: [tag.id] })
    }]
  }, [204]);

  await page.goto('/app/ledger/categories?view=tags');
  await page.getByRole('button', { name: 'Archive Pending project' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('Open batches affected: 1')).toBeVisible();
  await expect(dialog.getByText('Rows that can no longer be imported as new transactions with their current selections: 1')).toBeVisible();
  await expect(dialog.getByText('Change their selections or restore the archived item before importing them as new transactions.')).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Open Imports' })).toHaveAttribute('href', '/app/ledger/import');
  await dialog.getByRole('button', { name: 'Archive', exact: true }).click();
  await expect(dialog).toHaveCount(0);

  await page.goto(`/app/ledger/import?batch_id=${batch.batch.id}`);
  await page.getByRole('button', { name: 'Commit to ledger' }).click();
  await expect(page.getByText('1 failed — review the remaining rows to fix them')).toBeVisible();
  await page.getByRole('button', { name: 'Review remaining rows' }).click();
  await expect(page.getByText('transaction tag is invalid')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Commit to ledger' })).toBeVisible();
});

test('the category warning discards a count for the previous archive date and explains a failed read', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  await apiJSON(page, 'POST', '/api/v1/categories', csrfToken, { name: 'Date-specific warning', category_type: 'expense' });
  let releaseEarlier!: () => void;
  const earlier = new Promise<void>((resolve) => { releaseEarlier = resolve; });
  let finishEarlier!: () => void;
  const earlierFinished = new Promise<void>((resolve) => { finishEarlier = resolve; });
  await page.route('**/api/v1/reference-archive-impact?**', async (route) => {
    const date = new URL(route.request().url()).searchParams.get('effective_from');
    if (date === '2026-03-01') {
      await earlier;
      await route.fulfill({ json: { pending_imports: { newly_ineligible_rows: 9, may_need_review_rows: 0, affected_batches: 9, dividend_defaults_omitted: false } } });
      finishEarlier();
    } else if (date === '2026-03-03') {
      await route.fulfill({ status: 500, json: { error: { code: 'INTERNAL_ERROR', message: 'test failure' } } });
    } else if (date === '2026-03-04') {
      await route.fulfill({ status: 409, json: { error: { code: 'REFERENCE_VERSION_BACKDATED', message: 'date restriction', conflict_date: '2026-03-05' } } });
    } else {
      await route.fulfill({ json: { pending_imports: { newly_ineligible_rows: 2, may_need_review_rows: 0, affected_batches: 2, dividend_defaults_omitted: false } } });
    }
  });

  await page.goto('/app/ledger/categories');
  await page.getByRole('button', { name: 'Archive Date-specific warning' }).click();
  const dialog = page.getByRole('dialog');
  const date = dialog.locator('input[type=date]');
  await expect(dialog.getByText('Open batches affected: 2')).toBeVisible();
  const previousRequest = page.waitForRequest((request) =>
    new URL(request.url()).searchParams.get('effective_from') === '2026-03-01'
  );
  await date.fill('2026-03-01');
  await previousRequest;
  await date.fill('2026-03-02');
  await expect(dialog.getByText('Open batches affected: 2')).toBeVisible();
  releaseEarlier();
  await earlierFinished;
  await expect(dialog.getByText('Open batches affected: 9')).toHaveCount(0);

  await date.fill('2026-03-03');
  await expect(dialog.getByText('Could not check pending rows. Review open batches in Imports.')).toBeVisible();
  await expect(dialog.getByText('Open batches affected: 2')).toHaveCount(0);
  await expect(dialog.getByRole('link', { name: 'Open Imports' })).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Archive', exact: true })).toBeEnabled();

  await date.fill('2026-03-04');
  await expect(dialog.getByText(/cannot take effect before.*the date of the latest version/)).toBeVisible();
  await expect(dialog.getByText('Open batches affected: 2')).toHaveCount(0);
});
