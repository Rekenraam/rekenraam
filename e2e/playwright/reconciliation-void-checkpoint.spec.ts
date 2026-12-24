import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { createCashAccount, ensureCurrency, readyForLedger, pickReconcileAccount } from './support/ledger';
import { daysFromTodayISO, todayISO } from './support/dates';

/**
 * #248: a wrongly finished statement is recovered from the reconcile screen.
 * Cancelling the void writes nothing; confirming it with a reason moves the
 * checkpoint to history, and the next reconciliation offers its posting
 * preselected for re-verification. Phone-sized screen.
 */

test.use({ viewport: { width: 390, height: 844 } });

type Checkpoint = { id: number; status: string; void_reason?: string; invalidation_reason?: string };

test('a finished statement can be voided from the reconcile screen and reconciled again', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const day = todayISO();
  const movedOn = daysFromTodayISO(-2);
  const cash = await createCashAccount(page, csrfToken, `Void cash ${suffix}`, currencyID, movedOn);
  const income = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Void salary ${suffix}`, category_type: 'income'
  });
  const salary = await apiJSON<{ journal_entries: Array<{ postings: Array<{ id: number; account_id: number }> }> }>(
    page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: movedOn, status: 'posted', description: `Salary ${suffix}`,
      journal_entries: [{ entry_date: movedOn, postings: [
        { account_id: cash.id, commodity_id: currencyID, quantity_value: '20000', quantity_scale: 2 },
        { account_id: income.id, commodity_id: currencyID, quantity_value: '-20000', quantity_scale: 2 }
      ] }]
    });
  const salaryPosting = salary.journal_entries[0].postings.find((p) => p.account_id === cash.id)!;
  await apiJSON(page, 'POST', `/api/v1/accounts/${cash.id}/postings/reconciliation-status`, csrfToken, {
    posting_version_ids: [salaryPosting.id], status: 'cleared', cleared_on: day
  });
  const first = await apiJSON<{ id: number }>(page, 'POST', `/api/v1/accounts/${cash.id}/reconciliations/start`, csrfToken, {
    commodity_id: currencyID, source_kind: 'statement', statement_date: day,
    statement_balance_value: '20000', statement_balance_scale: 2
  });
  await apiJSON(page, 'POST', `/api/v1/reconciliations/${first.id}/finish`, csrfToken, { change_reason: 'wrong statement' });
  const checkpoints = async () =>
    (await apiJSON<{ checkpoints: Checkpoint[] }>(page, 'GET', `/api/v1/accounts/${cash.id}/reconciliation-checkpoints`)).checkpoints;

  await page.goto('/app/ledger/reconcile');
  await pickReconcileAccount(page, cash.name);
  const voidButton = page.getByRole('button', { name: `Void the statement of ${day}` });
  await expect(voidButton).toBeVisible();

  // Cancelling writes nothing.
  await voidButton.click();
  const dialog = page.getByRole('alertdialog', { name: 'Void this statement?' });
  await expect(dialog).toContainText(day);
  await expect(dialog).toContainText('200.00');
  await expect(dialog).toContainText('offered again');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();
  await expect(voidButton).toBeFocused();
  expect((await checkpoints()).map((c) => c.status)).toEqual(['active']);

  // A reason is required.
  await voidButton.click();
  await dialog.getByRole('button', { name: 'Void statement' }).click();
  await expect(dialog.getByText('Enter a reason to void this statement.')).toBeVisible();
  expect((await checkpoints()).map((c) => c.status)).toEqual(['active']);

  await dialog.getByLabel('Reason for voiding').fill(`Wrong balance ${suffix}`);
  await dialog.getByRole('button', { name: 'Void statement' }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('heading', { name: 'No longer current' })).toBeVisible();
  // The row that opened the dialog is gone; focus is on what happened to it.
  await expect(voidButton).toBeHidden();
  await expect(page.getByRole('status').filter({ hasText: `The statement of ${day} was voided.` })).toBeFocused();
  await expect(page.getByText(`Wrong balance ${suffix}`)).toBeVisible();
  await expect(page.getByText('This account has not been reconciled yet.')).toBeVisible();
  expect(await checkpoints()).toEqual([
    expect.objectContaining({ status: 'voided', void_reason: `Wrong balance ${suffix}` })
  ]);

  // The next reconciliation offers the posting again, preselected.
  await page.getByLabel('Statement closing date').fill(day);
  await page.getByLabel('Statement ending balance').fill('200.00');
  await page.getByRole('button', { name: 'Start reconciling' }).click();
  const reverify = page.getByRole('row').filter({ hasText: `Salary ${suffix}` });
  await expect(reverify.getByText('Re-verify')).toBeVisible();
  await expect(reverify.getByRole('checkbox')).toBeChecked();
  await expect(page.getByText('Balanced')).toBeVisible();
  // No void action while a session is open.
  await expect(page.getByRole('button', { name: /^Void the statement/ })).toHaveCount(0);
});

for (const committed of [true, false]) {
  test(`a failed statement void ${committed ? 'that committed closes as voided' : 'before saving keeps the dialog to retry'} (#644 sweep)`, async ({ page }) => {
    const { csrfToken, currencyID } = await readyForLedger(page);
    const suffix = Date.now();
    const day = todayISO();
    const cash = await createCashAccount(page, csrfToken, `Lost void ${suffix}`, currencyID, daysFromTodayISO(-2));
    const session = await apiJSON<{ id: number }>(page, 'POST', `/api/v1/accounts/${cash.id}/reconciliations/start`, csrfToken, {
      commodity_id: currencyID, source_kind: 'statement', statement_date: day,
      statement_balance_value: '0', statement_balance_scale: 2
    });
    await apiJSON(page, 'POST', `/api/v1/reconciliations/${session.id}/finish`, csrfToken, { change_reason: 'empty statement' });
    const checkpoints = async () =>
      (await apiJSON<{ checkpoints: Checkpoint[] }>(page, 'GET', `/api/v1/accounts/${cash.id}/reconciliation-checkpoints`)).checkpoints;
    let voidRequests = 0;
    await page.route(`**/api/v1/reconciliation-checkpoints/*/void`, async (route) => {
      voidRequests++;
      if (voidRequests > 1) return route.continue();
      if (committed) expect((await route.fetch()).ok()).toBe(true);
      await route.abort('failed');
    });

    await page.goto('/app/ledger/reconcile');
    await pickReconcileAccount(page, cash.name);
    await page.getByRole('button', { name: `Void the statement of ${day}` }).click();
    const dialog = page.getByRole('alertdialog', { name: 'Void this statement?' });
    await dialog.getByLabel('Reason for voiding').fill('Lost response');
    await dialog.getByRole('button', { name: 'Void statement' }).click();

    try {
      if (committed) {
        await expect(dialog).toBeHidden();
        await expect(page.getByRole('status').filter({ hasText: `The statement of ${day} was voided.` })).toBeVisible();
        await expect(page.getByText('This account has not been reconciled yet.')).toBeVisible();
      } else {
        await expect(dialog.getByRole('alert')).toBeVisible();
        expect((await checkpoints()).map((c) => c.status)).toEqual(['active']);
        await dialog.getByRole('button', { name: 'Void statement' }).click();
        await expect(dialog).toBeHidden();
        await expect(page.getByText('This account has not been reconciled yet.')).toBeVisible();
      }
    } finally {
      await page.unrouteAll({ behavior: 'wait' });
    }
    expect(await checkpoints()).toEqual([expect.objectContaining({ status: 'voided', void_reason: 'Lost response' })]);
    expect(voidRequests).toBe(committed ? 1 : 2);
  });
}

// https://github.com/Rekenraam/rekenraam/issues/212: a statement another tab
// invalidated after this list loaded cannot be voided. Its history keeps saying
// Invalidated, and the owner is told so whether or not the refusal arrives. The
// same change ends every later statement too, in each currency it moved, and the
// cached register shows none of them as reconciled.
for (const response of ['delivered', 'lost', 'unchecked'] as const) {
  const outcome = {
    delivered: 'shows it as invalidated',
    lost: 'shows it as invalidated when the refusal is lost',
    unchecked: 'keeps the dialog while its status cannot be read'
  }[response];
  test(`voiding a statement invalidated meanwhile ${outcome}`, async ({ page }) => {
    const { csrfToken, currencyID } = await readyForLedger(page);
    const suffix = Date.now();
    const day = daysFromTodayISO(-1);
    const movedOn = daysFromTodayISO(-2);
    const chf = await ensureCurrency(page, csrfToken, 'CHF', 'Swiss franc');
    expect(chf).not.toBe(currencyID);
    // A receivable needs no default currency, so it takes postings in both.
    const cash = await apiJSON<{ id: number; name: string }>(page, 'POST', '/api/v1/accounts', csrfToken, {
      name: `Stale void ${suffix}`, account_class: 'asset', account_kind: 'receivable', allows_postings: true, opened_on: movedOn
    });
    const income = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
      name: `Stale void income ${suffix}`, category_type: 'income'
    });
    for (const [commodityID, statementDate] of [[currencyID, day], [currencyID, todayISO()], [chf, todayISO()]] as const) {
      const session = await apiJSON<{ id: number }>(page, 'POST', `/api/v1/accounts/${cash.id}/reconciliations/start`, csrfToken, {
        commodity_id: commodityID, source_kind: 'statement', statement_date: statementDate,
        statement_balance_value: '0', statement_balance_scale: 2
      });
      await apiJSON(page, 'POST', `/api/v1/reconciliations/${session.id}/finish`, csrfToken, { change_reason: 'empty statement' });
    }
    const checkpoints = async () =>
      (await apiJSON<{ checkpoints: Checkpoint[] }>(page, 'GET', `/api/v1/accounts/${cash.id}/reconciliation-checkpoints`)).checkpoints;

    // Reached from the register, so its cached page still holds the statement rows.
    await page.goto(`/app/ledger/accounts/${cash.id}/register`);
    const statementRow = page.locator('[data-register-statement]');
    await expect(statementRow).toHaveCount(3);
    await statementRow.filter({ hasNotText: 'CHF' }).first().getByRole('link', { name: 'Open in Reconcile' }).click();
    const voidButton = page.getByRole('button', { name: `Void the statement of ${day}` });
    await voidButton.click();
    const dialog = page.getByRole('alertdialog', { name: 'Void this statement?' });
    await dialog.getByLabel('Reason for voiding').fill('Wrong statement');

    const lateReason = `Entered late ${suffix}`;
    const reviewed = (await checkpoints()).map((checkpoint) => checkpoint.id);
    await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: movedOn, status: 'posted', description: `Late salary ${suffix}`,
      reconciliation_override: true, reconciliation_override_checkpoint_ids: reviewed, change_reason: lateReason,
      journal_entries: [currencyID, chf].map((commodityID) => ({ entry_date: movedOn, postings: [
        { account_id: cash.id, commodity_id: commodityID, quantity_value: '20000', quantity_scale: 2 },
        { account_id: income.id, commodity_id: commodityID, quantity_value: '-20000', quantity_scale: 2 }
      ] }))
    });
    const invalidated = await checkpoints();
    expect(invalidated).toHaveLength(3);
    for (const checkpoint of invalidated) {
      expect(checkpoint).toMatchObject({ status: 'invalidated', invalidation_reason: lateReason });
    }

    const refusals: number[] = [];
    let statusReadsFail = response === 'unchecked';
    await page.route('**/api/v1/reconciliation-checkpoints/*/void', async (route) => {
      const answer = await route.fetch();
      refusals.push(answer.status());
      if (response === 'lost') return route.abort('failed');
      await route.fulfill({ response: answer });
    });
    await page.route(`**/api/v1/accounts/${cash.id}/reconciliation-checkpoints*`, (route) =>
      statusReadsFail ? route.abort('failed') : route.continue());

    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => { release = resolve; });
    try {
      await dialog.getByRole('button', { name: 'Void statement' }).click();
      if (response === 'unchecked') {
        await expect(dialog.getByRole('alert')).toContainText('This action conflicts with the current state.');
        await expect(dialog.getByLabel('Reason for voiding')).toHaveValue('Wrong statement');
        statusReadsFail = false;
        await dialog.getByRole('button', { name: 'Void statement' }).click();
      }
      await expect(dialog).toBeHidden();
      const notice = page.getByRole('status').filter({
        hasText: `The statement of ${day} was already invalidated by another change, so it was not voided.`
      });
      await expect(notice).toBeFocused();
      await expect(voidButton).toBeHidden();
      await expect(notice).toBeFocused();
      await expect(page.getByRole('row').filter({ hasText: day }).filter({ hasText: lateReason })).toContainText('Invalidated');
      await expect(page.getByText('This account has not been reconciled yet.')).toBeVisible();
      expect(refusals).toEqual(response === 'unchecked' ? [409, 409] : [409]);
      expect(await checkpoints()).toEqual(invalidated);

      // With the register's refetch held, only its cached page can be on screen.
      let refetches = 0;
      await page.route(`**/api/v1/accounts/${cash.id}/register**`, async (route) => {
        refetches++;
        await held;
        await route.continue();
      });
      await page.goBack();
      await expect(page).toHaveURL(new RegExp(`/accounts/${cash.id}/register`));
      await expect.poll(() => refetches).toBeGreaterThan(0);
      await expect(page.getByText('No transactions', { exact: true })).toBeVisible();
      await expect(statementRow).toHaveCount(0);
      release();
      await expect(page.getByText(`Late salary ${suffix}`).first()).toBeVisible();
      await expect(statementRow).toHaveCount(0);
    } finally {
      release();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

test('the message about a voided statement leaves with its currency', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const day = todayISO();
  const chf = await ensureCurrency(page, csrfToken, 'CHF', 'Swiss franc');
  expect(chf).not.toBe(currencyID);
  const account = await createCashAccount(page, csrfToken, `Two currencies ${suffix}`, currencyID, daysFromTodayISO(-2));
  for (const commodityID of [currencyID, chf]) {
    const session = await apiJSON<{ id: number }>(page, 'POST', `/api/v1/accounts/${account.id}/reconciliations/start`, csrfToken, {
      commodity_id: commodityID, source_kind: 'statement', statement_date: day,
      statement_balance_value: '0', statement_balance_scale: 2
    });
    await apiJSON(page, 'POST', `/api/v1/reconciliations/${session.id}/finish`, csrfToken, { change_reason: 'empty statement' });
  }

  // The default currency stays on offer once its only statement is voided.
  await page.goto(`/app/ledger/reconcile?account=${account.id}`);
  const voidButton = page.getByRole('button', { name: `Void the statement of ${day}` });
  await voidButton.click();
  const dialog = page.getByRole('alertdialog', { name: 'Void this statement?' });
  await dialog.getByLabel('Reason for voiding').fill('Wrong currency');
  await dialog.getByRole('button', { name: 'Void statement' }).click();
  const notice = page.getByRole('status').filter({ hasText: `The statement of ${day} was voided.` });
  await expect(notice).toBeVisible();

  await page.locator('#reconcile-commodity').selectOption(String(chf));
  await expect(voidButton).toBeVisible();
  await expect(notice).toHaveCount(0);
});
