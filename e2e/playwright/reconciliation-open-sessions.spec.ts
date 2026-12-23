import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { daysFromTodayISO, todayISO } from './support/dates';
import { createCashAccount, ensureCurrency, pickReconcileAccount, readyForLedger } from './support/ledger';

/**
 * https://github.com/Rekenraam/rekenraam/issues/71: the Reconcile start form lists the selected
 * account's unfinished sessions, to resume with their saved selection or
 * discard.
 */

const mediumDate = (iso: string) =>
  new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeZone: 'UTC' }).format(new Date(`${iso}T00:00:00Z`));

async function fixture(page: Page) {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const now = new Date();
  const day = todayISO(now);
  const earlierDay = daysFromTodayISO(-1, now);
  const suffix = now.getTime();
  const description = `Open session deposit ${suffix}`;
  const account = await createCashAccount(page, csrfToken, `Open session cash ${suffix}`, currencyID, earlierDay);
  const income = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Open session income ${suffix}`, category_type: 'income'
  });
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: day, status: 'posted', description,
    journal_entries: [{ entry_date: day, postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '5000', quantity_scale: 2 },
      { account_id: income.id, commodity_id: currencyID, quantity_value: '-5000', quantity_scale: 2 }
    ] }]
  });

  const lookupPath = `/api/v1/accounts/${account.id}/reconciliation`;
  const list = page.getByRole('region', { name: 'Unfinished reconciliations', exact: true });
  return {
    csrfToken, currencyID, account, day, earlierDay, lookupPath, list,
    url: `/app/ledger/reconcile?account=${account.id}`,
    posting: page.getByRole('checkbox', { name: description, exact: true }),
    row: (date: string) => list.getByRole('listitem').filter({ hasText: `Statement dated ${mediumDate(date)}` }),
    startTitle: page.getByRole('heading', { name: 'Start a reconciliation', exact: true }),
    sessionTitle: page.getByRole('heading', { name: 'Clear postings', exact: true }),
    back: page.getByRole('button', { name: 'Reconcile', exact: true }),
    async fillStart(date: string, balance: string) {
      await page.getByLabel('Statement closing date', { exact: true }).fill(date);
      await page.getByLabel('Statement ending balance', { exact: true }).fill(balance);
    },
    async start(date: string, balance: string) {
      await this.fillStart(date, balance);
      const started = page.waitForResponse(`**/api/v1/accounts/${account.id}/reconciliations/start`);
      await page.getByRole('button', { name: 'Start reconciling', exact: true }).click();
      const { id } = await (await started).json();
      return `/api/v1/reconciliations/${id}`;
    },
    /** A session started without this page, as another device would. */
    startElsewhere: (date: string, cents: string, commodityID = currencyID) =>
      apiJSON<{ id: number }>(page, 'POST', `/api/v1/accounts/${account.id}/reconciliations/start`, csrfToken, {
        commodity_id: commodityID, source_kind: 'statement', statement_date: date,
        statement_balance_value: cents, statement_balance_scale: 2
      }),
    checkpoints: async () =>
      (await apiJSON<{ checkpoints: unknown[] }>(page, 'GET', `/api/v1/accounts/${account.id}/reconciliation-checkpoints`)).checkpoints
  };
}

for (const leave of ['a reload', 'Back'] as const) {
  test(`an open session resumes with its saved selection after ${leave}`, async ({ page }) => {
    const f = await fixture(page);
    await f.startElsewhere(f.earlierDay, '1700');
    await page.goto(f.url);
    const sessionPath = await f.start(f.day, '1234.50');
    await expect(f.posting).toBeEnabled();
    const saved = page.waitForResponse((response) => response.request().method() === 'PATCH');
    await f.posting.check();
    await saved;
    await expect(f.posting).toBeEnabled();

    const lookups: string[] = [];
    page.on('request', (request) => {
      if (new URL(request.url()).pathname === f.lookupPath) lookups.push(request.url());
    });
    if (leave === 'a reload') await page.goto(f.url);
    else await f.back.click();

    const row = f.row(f.day);
    await expect(row).toContainText('1,234.50');
    await expect(row).toContainText('1,184.50');
    await expect(row).toContainText('1 posting selected');
    await expect(f.list.getByRole('listitem')).toHaveCount(2);
    await expect(f.list.getByRole('listitem').first()).toContainText(mediumDate(f.day));
    expect(lookups, 'one lookup, however many sessions are open').toHaveLength(1);

    const opened = page.waitForResponse((response) => new URL(response.url()).pathname === sessionPath);
    await row.getByRole('button', { name: 'Resume', exact: true }).click();
    await opened;
    await expect(f.sessionTitle).toBeFocused();
    await expect(f.posting).toBeChecked();
    expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'open' });
  });
}

test('Resume shows the selection saved on another device, not this tab\'s earlier copy', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.day, '50.00');
  await expect(f.posting).toBeEnabled();
  await expect(f.posting).not.toBeChecked();
  await f.back.click();
  await expect(f.row(f.day)).toBeVisible();

  const session = await apiJSON<{ candidates: Array<{ posting_id: number }> }>(page, 'GET', sessionPath);
  await apiJSON(page, 'PATCH', sessionPath, f.csrfToken, {
    posting_version_ids: session.candidates.map((posting) => posting.posting_id)
  });
  await f.row(f.day).getByRole('button', { name: 'Resume', exact: true }).click();
  await expect(f.sessionTitle).toBeFocused();
  await expect(f.posting).toBeChecked();
});

test('discarding listed sessions voids them without a checkpoint or a reload', async ({ page }) => {
  const f = await fixture(page);
  const later = await f.startElsewhere(f.day, '5000');
  const earlier = await f.startElsewhere(f.earlierDay, '0');
  await page.goto(f.url);
  await expect(f.list.getByRole('listitem')).toHaveCount(2);

  for (const [date, session] of [[f.day, later], [f.earlierDay, earlier]] as const) {
    await f.row(date).getByRole('button', { name: 'Discard', exact: true }).click();
    const outcome = page.getByRole('status').filter({ hasText: 'Discarded reconciliation' });
    await expect(outcome).toContainText(mediumDate(date));
    await expect(outcome).toBeFocused();
    await expect(f.row(date)).toHaveCount(0);
    expect(await apiJSON(page, 'GET', `/api/v1/reconciliations/${session.id}`)).toMatchObject({ status: 'voided' });
  }
  await expect(f.list).toHaveCount(0);
  await expect(f.startTitle).toBeVisible();
  expect(await f.checkpoints()).toEqual([]);
});

test('an open session shows only with its own currency selected', async ({ page }) => {
  const f = await fixture(page);
  const euro = await ensureCurrency(page, f.csrfToken, 'EUR', 'Euro');
  await f.startElsewhere(f.day, '5000');
  await f.startElsewhere(f.earlierDay, '700', euro);
  await page.goto(f.url);

  await expect(f.row(f.day)).toBeVisible();
  await expect(f.list.getByRole('listitem')).toHaveCount(1);
  await page.getByLabel('Currency', { exact: true }).selectOption({ label: 'EUR' });
  await expect(f.row(f.earlierDay)).toBeVisible();
  await expect(f.list.getByRole('listitem')).toHaveCount(1);
});

test('a session whose late Finish failed is listed after Back from a newer one', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const earlierSession = await f.start(f.earlierDay, '0.00');
  await page.getByLabel('Reason', { exact: true }).fill('Verified the earlier statement');
  const arrived = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  await page.route(`**${earlierSession}/finish`, async (route) => {
    arrived.resolve();
    await release.promise;
    await route.abort('failed');
  });
  try {
    await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
    await arrived.promise;
    await f.back.click();
    await f.start(f.day, '50.00');
    await expect(f.sessionTitle).toBeVisible();
    const failed = page.waitForEvent('requestfailed', (request) => request.url().endsWith('/finish'));
    release.resolve();
    await failed;
    await f.back.click();

    await expect(f.list.getByRole('listitem')).toHaveCount(2);
    await f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true }).click();
    await expect(f.sessionTitle).toBeFocused();
    expect(await apiJSON(page, 'GET', earlierSession)).toMatchObject({ status: 'open' });
  } finally {
    release.resolve();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

for (const action of ['Resume', 'Discard'] as const) {
  test(`${action} on a session finished on another device shows it finished and drops it`, async ({ page }) => {
    const f = await fixture(page);
    const session = await f.startElsewhere(f.earlierDay, '0');
    await page.goto(f.url);
    await expect(f.row(f.earlierDay)).toBeVisible();
    await apiJSON(page, 'POST', `/api/v1/reconciliations/${session.id}/finish`, f.csrfToken, { change_reason: 'finished elsewhere' });

    const writes: string[] = [];
    page.on('request', (request) => {
      if (request.method() !== 'GET') writes.push(new URL(request.url()).pathname);
    });
    await f.row(f.earlierDay).getByRole('button', { name: action, exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Finished reconciliation' })).toContainText(f.account.name);
    await expect(f.list).toHaveCount(0);
    await expect(f.startTitle).toBeVisible();
    // Discard's own request is refused (https://github.com/Rekenraam/rekenraam/issues/70); Resume sends no write at all.
    expect(writes).toEqual(action === 'Resume' ? [] : [`/api/v1/reconciliations/${session.id}/void`]);
    expect(await apiJSON(page, 'GET', `/api/v1/reconciliations/${session.id}`)).toMatchObject({ status: 'finished' });
    expect(await f.checkpoints()).toEqual([expect.objectContaining({ status: 'active' })]);
  });
}

test('a started session whose response was lost is listed', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  await f.fillStart(f.day, '50.00');
  await expect(page.getByRole('button', { name: 'Start reconciling', exact: true })).toBeEnabled();
  await expect(f.list).toHaveCount(0);
  await page.route('**/reconciliations/start', async (route) => {
    expect((await route.fetch()).ok()).toBe(true);
    await route.abort('failed');
  }, { times: 1 });
  await page.getByRole('button', { name: 'Start reconciling', exact: true }).click();
  await expect(page.locator('#reconcile-start-error')).toBeVisible();
  await expect(f.row(f.day)).toBeVisible();
});

test('a failed list refresh hides the old sessions and offers a retry', async ({ page }) => {
  const f = await fixture(page);
  await f.startElsewhere(f.day, '5000');
  await f.startElsewhere(f.earlierDay, '0');
  await page.goto(f.url);
  await expect(f.list.getByRole('listitem')).toHaveCount(2);
  await page.route(`**${f.lookupPath}`, (route) => route.abort('failed'));
  await f.row(f.day).getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(page.locator('#reconcile-open-load-error')).toBeVisible();
  await expect(f.list.getByRole('listitem')).toHaveCount(0);
  await page.unrouteAll({ behavior: 'wait' });
  await f.list.getByRole('button', { name: 'Try again', exact: true }).click();
  await expect(f.list.getByRole('listitem')).toHaveCount(1);
  await expect(f.row(f.earlierDay)).toBeVisible();
});

test('the open-session list is accessible and fits a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const f = await fixture(page);
  await f.startElsewhere(f.day, '5000');
  await page.goto(f.url);
  const resume = f.row(f.day).getByRole('button', { name: 'Resume', exact: true });
  await expect(resume).toBeVisible();
  await expectNoAccessibilityViolations(page, 'reconcile open sessions');
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
  await resume.click();
  await expect(f.sessionTitle).toBeFocused();
});

/** Holds the first matching request before it reaches the server. */
async function holdFirst(page: Page, path: string, method: string, then: 'continue' | 'abort' = 'continue') {
  const arrived = Promise.withResolvers<void>();
  const release = Promise.withResolvers<void>();
  let held = false;
  await page.route(`**${path}`, async (route) => {
    if (held || route.request().method() !== method) return route.fallback();
    held = true;
    arrived.resolve();
    await release.promise;
    await (then === 'abort' ? route.abort('failed') : route.continue());
  });
  return { arrived: arrived.promise, release: () => release.resolve() };
}

for (const leave of ['Back', 'another page'] as const) {
  test(`Resume after ${leave} waits for a pending selection, so Finish cannot use the old one`, async ({ page }) => {
    const f = await fixture(page);
    await page.goto(f.url);
    const sessionPath = await f.start(f.day, '50.00');
    const saved = page.waitForResponse((response) => response.request().method() === 'PATCH');
    await f.posting.check();
    await saved;
    const finish = page.getByRole('button', { name: 'Finish reconciliation', exact: true });
    await expect(finish).toBeEnabled();

    const held = await holdFirst(page, sessionPath, 'PATCH');
    try {
      await f.posting.uncheck();
      await held.arrived;
      if (leave === 'Back') {
        await f.back.click();
      } else {
        // In-app navigation keeps the request alive; a page load would cancel it.
        await page.getByRole('link', { name: 'Payees', exact: true }).click();
        await expect(page).toHaveURL(/payees/);
        await page.goBack();
      }
      const reads: string[] = [];
      page.on('request', (request) => {
        if (request.method() === 'GET' && new URL(request.url()).pathname === sessionPath) reads.push(request.url());
      });
      await f.row(f.day).getByRole('button', { name: 'Resume', exact: true }).click();
      await expect(f.list.getByRole('button', { name: 'Opening…', exact: true })).toBeVisible();
      await expect(finish).toHaveCount(0);
      expect(reads, 'the saved session is read only once the write has settled').toEqual([]);
      held.release();
      await expect(f.sessionTitle).toBeFocused();
      await expect(f.posting).not.toBeChecked();
      await expect(finish).toBeDisabled();
      expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'open', selected_postings: [] });
      expect(await f.checkpoints()).toEqual([]);
    } finally {
      held.release();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

test('Resume waits for the status read after a failed Finish and keeps its reason', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.earlierDay, '0.00');
  const reason = page.getByLabel('Reason', { exact: true });
  await reason.fill('Verified the earlier statement');
  await page.route(`**${sessionPath}/finish`, (route) => route.abort('failed'), { times: 1 });
  const held = await holdFirst(page, sessionPath, 'GET');
  try {
    await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
    await held.arrived;
    await f.back.click();
    await f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true }).click();
    await expect(f.list.getByRole('button', { name: 'Opening…', exact: true })).toBeVisible();
    await expect(f.sessionTitle).toHaveCount(0);
    held.release();
    await expect(f.sessionTitle).toBeFocused();
    await expect(reason).toHaveValue('Verified the earlier statement');
  } finally {
    held.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('Resume waits for a Discard still pending from the list, even after a currency switch', async ({ page }) => {
  const f = await fixture(page);
  const euro = await ensureCurrency(page, f.csrfToken, 'EUR', 'Euro');
  // Balanced, so nothing but the wait keeps Finish from being offered.
  const session = await f.startElsewhere(f.earlierDay, '0');
  await f.startElsewhere(f.day, '700', euro);
  await page.goto(f.url);
  const held = await holdFirst(page, `/api/v1/reconciliations/${session.id}/void`, 'POST');
  try {
    await f.row(f.earlierDay).getByRole('button', { name: 'Discard', exact: true }).click();
    await held.arrived;
    const currency = page.getByLabel('Currency', { exact: true });
    await currency.selectOption({ label: 'EUR' });
    await expect(f.row(f.day)).toBeVisible();
    await currency.selectOption({ label: 'USD' });
    await f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true }).click();
    await expect(f.list.getByRole('button', { name: 'Opening…', exact: true })).toBeVisible();
    await expect(f.sessionTitle).toHaveCount(0);
    held.release();
    await expect(page.getByRole('status').filter({ hasText: 'Discarded reconciliation' })).toBeFocused();
    await expect(f.sessionTitle).toHaveCount(0);
    expect(await apiJSON(page, 'GET', `/api/v1/reconciliations/${session.id}`)).toMatchObject({ status: 'voided' });
    expect(await f.checkpoints()).toEqual([]);
  } finally {
    held.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

for (const result of ['commits', 'fails'] as const) {
  test(`Return waits for a Discard still pending from the list that ${result}`, async ({ page }) => {
    const f = await fixture(page);
    await page.goto(f.url);
    const sessionPath = await f.start(f.earlierDay, '0.00');
    const reason = page.getByLabel('Reason', { exact: true });
    await reason.fill('Verified the earlier statement');
    const finishing = await holdFirst(page, `${sessionPath}/finish`, 'POST', 'abort');
    const discarding = await holdFirst(page, `${sessionPath}/void`, 'POST', result === 'fails' ? 'abort' : 'continue');
    try {
      await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
      await finishing.arrived;
      await f.back.click();
      await expect(f.startTitle).toBeVisible();
      finishing.release();
      const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
      await expect(back).toBeVisible();
      await f.row(f.earlierDay).getByRole('button', { name: 'Discard', exact: true }).click();
      await discarding.arrived;
      await back.click();
      await expect(page.getByRole('status').filter({ hasText: 'Checking' })).toBeVisible();
      await expect(f.sessionTitle).toHaveCount(0);
      discarding.release();
      if (result === 'commits') {
        await expect(page.getByRole('status').filter({ hasText: 'Discarded reconciliation' })).toBeFocused();
        await expect(f.sessionTitle).toHaveCount(0);
        await expect(f.list).toHaveCount(0);
        expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'voided' });
      } else {
        await expect(f.sessionTitle).toBeFocused();
        await expect(reason).toHaveValue('Verified the earlier statement');
        await expect(page.getByRole('button', { name: 'Finish reconciliation', exact: true })).toBeEnabled();
      }
      expect(await f.checkpoints()).toEqual([]);
    } finally {
      finishing.release();
      discarding.release();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

for (const [action, edit] of [['Return', 'another account'], ['Return', 'a typed balance'], ['Resume', 'a typed balance']] as const) {
  test(`${action} answered after ${edit} keeps the newer statement draft`, async ({ page }) => {
    const f = await fixture(page);
    const other = await createCashAccount(page, f.csrfToken, `Other cash ${Date.now()}`, f.currencyID, f.earlierDay);
    await page.goto(f.url);
    const sessionPath = await f.start(f.earlierDay, '0.00');
    await page.getByLabel('Reason', { exact: true }).fill('Verified the earlier statement');
    const finishing = await holdFirst(page, `${sessionPath}/finish`, 'POST', 'abort');
    await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
    await finishing.arrived;
    await f.back.click();
    await expect(f.startTitle).toBeVisible();
    finishing.release();
    const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
    await expect(back).toBeVisible();
    const opener = action === 'Return' ? back : f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true });
    // The list has settled the form's account and currency.
    await expect(f.row(f.earlierDay)).toBeVisible();

    const held = await holdFirst(page, sessionPath, 'GET');
    try {
      await opener.click();
      await held.arrived;
      if (edit === 'another account') await pickReconcileAccount(page, other.name);
      const balance = page.getByLabel('Statement ending balance', { exact: true });
      await balance.fill('42.00');
      const url = page.url();
      const answered = page.waitForResponse((response) => new URL(response.url()).pathname === sessionPath);
      held.release();
      await answered;
      // Return is offered again, and Resume's row is usable again.
      await expect(opener).toBeEnabled();
      await expect(f.startTitle).toBeVisible();
      await expect(f.sessionTitle).toHaveCount(0);
      await expect(balance).toHaveValue('42.00');
      await expect(balance).toBeFocused();
      expect(page.url()).toBe(url);
    } finally {
      held.release();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

for (const last of ['Resume', 'Return'] as const) {
  test(`the last of two overlapping open actions wins: ${last}`, async ({ page }) => {
    const f = await fixture(page);
    await page.goto(f.url);
    // Return offers the earlier statement; Resume is used on the later one.
    const returning = await f.start(f.earlierDay, '0.00');
    await page.getByLabel('Reason', { exact: true }).fill('Verified the earlier statement');
    const finishing = await holdFirst(page, `${returning}/finish`, 'POST', 'abort');
    await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
    await finishing.arrived;
    const other = await f.startElsewhere(f.day, '5000');
    const resuming = `/api/v1/reconciliations/${other.id}`;
    await f.back.click();
    await expect(f.startTitle).toBeVisible();
    finishing.release();
    const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
    await expect(back).toBeVisible();
    const resume = f.row(f.day).getByRole('button', { name: 'Resume', exact: true });
    await expect(resume).toBeVisible();

    const reads = { Return: await holdFirst(page, returning, 'GET'), Resume: await holdFirst(page, resuming, 'GET') };
    const paths = { Return: returning, Resume: resuming };
    const buttons = { Return: back, Resume: resume };
    const first = last === 'Resume' ? 'Return' : 'Resume';
    try {
      for (const action of [first, last] as const) {
        await buttons[action].click();
        await reads[action].arrived;
      }
      const answered = page.waitForResponse((response) => new URL(response.url()).pathname === paths[first]);
      reads[first].release();
      await answered;
      // The first action has ended without opening its session.
      if (first === 'Return') await expect(back).toBeVisible();
      else await expect(resume).toBeEnabled();
      await expect(f.sessionTitle).toHaveCount(0);
      reads[last].release();
      await expect(f.sessionTitle).toBeFocused();
      await expect(page.getByText('Statement date:').locator('span').last()).toHaveText(last === 'Resume' ? f.day : f.earlierDay);
    } finally {
      reads.Return.release();
      reads.Resume.release();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

test('a session whose starting balance is out of date offers only Discard', async ({ page }) => {
  const f = await fixture(page);
  const stale = await f.startElsewhere(f.day, '0');
  await f.startElsewhere(f.earlierDay, '0');
  await page.goto(f.url);
  await f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true }).click();
  await page.getByLabel('Reason', { exact: true }).fill('Matched the earlier statement');
  await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Reconciliation complete', exact: true })).toBeVisible();
  await page.goto(f.url);

  const row = f.row(f.day);
  await expect(row).toContainText("so it can't be finished");
  await expect(row).not.toContainText('Difference');
  await expect(row.getByRole('button', { name: 'Resume', exact: true })).toHaveCount(0);
  await expectNoAccessibilityViolations(page, 'reconcile stale open session');
  await row.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Discarded reconciliation' })).toBeFocused();
  expect(await apiJSON(page, 'GET', `/api/v1/reconciliations/${stale.id}`)).toMatchObject({ status: 'voided' });
});

test('discarding another session keeps Return and its reason', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.earlierDay, '0.00');
  const reason = page.getByLabel('Reason', { exact: true });
  await reason.fill('Verified the earlier statement');
  const finishing = await holdFirst(page, `${sessionPath}/finish`, 'POST', 'abort');
  await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
  await finishing.arrived;
  await f.startElsewhere(f.day, '5000');
  await f.back.click();
  await expect(f.startTitle).toBeVisible();
  finishing.release();
  const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
  await expect(back).toBeVisible();

  await f.row(f.day).getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Discarded reconciliation' })).toBeFocused();
  await expect(f.row(f.day)).toHaveCount(0);
  await back.click();
  await expect(f.sessionTitle).toBeFocused();
  await expect(reason).toHaveValue('Verified the earlier statement');
});

test('a session just started is listed after leaving by the navigation', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  await f.start(f.day, '50.00');
  await expect(f.sessionTitle).toBeVisible();
  await page.getByRole('link', { name: 'Payees', exact: true }).click();
  await expect(page).toHaveURL(/payees/);
  await page.goBack();
  await expect(f.row(f.day)).toBeVisible();
});

test('a status retry started during Resume cannot restore an older selection', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.day, '50.00');
  const saved = page.waitForResponse((response) => response.request().method() === 'PATCH');
  await f.posting.check();
  await saved;
  await page.getByLabel('Reason', { exact: true }).fill('Verified the statement');

  // Finish and its status read both fail; later reads are answered late, with
  // what the server held when they arrived.
  await page.route(`**${sessionPath}/finish`, (route) => route.abort('failed'), { times: 1 });
  const releases: Array<() => void> = [];
  let reads = 0;
  await page.route(`**${sessionPath}`, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    reads++;
    if (reads === 1) return route.abort('failed');
    const response = await route.fetch();
    const release = Promise.withResolvers<void>();
    releases.push(release.resolve);
    await release.promise;
    await route.fulfill({ response });
  });
  try {
    await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
    const retry = page.getByRole('button', { name: 'Check status again', exact: true });
    await expect(retry).toBeVisible();
    await f.back.click();
    await f.row(f.day).getByRole('button', { name: 'Resume', exact: true }).click();
    await expect.poll(() => releases.length).toBe(1);
    await retry.click();
    releases[0]();
    await expect(f.sessionTitle).toBeFocused();
    await expect(f.posting).toBeEnabled();

    const deselected = page.waitForResponse((response) => response.request().method() === 'PATCH');
    await f.posting.uncheck();
    await deselected;
    await expect(f.posting).toBeEnabled();
    for (const release of releases) release();
    await page.unrouteAll({ behavior: 'wait' });
    await page.evaluate(() => new Promise((resolve) => setTimeout(resolve, 200)));
    await expect(f.posting).not.toBeChecked();
    expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'open', selected_postings: [] });
  } finally {
    for (const release of releases) release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('Discard asks first when the session has selected postings', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.day, '50.00');
  const saved = page.waitForResponse((response) => response.request().method() === 'PATCH');
  await f.posting.check();
  await saved;
  await page.goto(f.url);
  const discard = f.row(f.day).getByRole('button', { name: 'Discard', exact: true });
  const dialog = page.getByRole('alertdialog', { name: `Discard the reconciliation dated ${mediumDate(f.day)}?`, exact: true });

  for (const dismiss of ['Keep it', 'Escape'] as const) {
    await discard.click();
    await expect(dialog).toContainText('1 selected posting will be cleared');
    await expect(dialog.getByRole('button', { name: 'Keep it', exact: true })).toBeFocused();
    if (dismiss === 'Escape') await page.keyboard.press('Escape');
    else {
      await expectNoAccessibilityViolations(page, 'reconcile discard confirmation');
      await dialog.getByRole('button', { name: 'Keep it', exact: true }).click();
    }
    await expect(dialog).toHaveCount(0);
    await expect(discard).toBeFocused();
    expect((await apiJSON<{ status: string; selected_postings: unknown[] }>(page, 'GET', sessionPath))).toMatchObject({ status: 'open', selected_postings: [expect.anything()] });
  }

  await discard.click();
  await dialog.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Discarded reconciliation' })).toBeFocused();
  await expect(f.list).toHaveCount(0);
  expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'voided' });
});

test('Discard asks about a selection still being saved when the list loaded', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.day, '50.00');
  await expect(f.posting).toBeEnabled();
  const saving = await holdFirst(page, sessionPath, 'PATCH');
  const writes: string[] = [];
  page.on('request', (request) => {
    if (request.method() === 'POST') writes.push(new URL(request.url()).pathname);
  });
  try {
    await f.posting.click();
    await saving.arrived;
    await f.back.click();
    await expect(f.row(f.day)).toContainText('0 postings selected');
    await f.row(f.day).getByRole('button', { name: 'Discard', exact: true }).click();
    saving.release();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toContainText('1 selected posting will be cleared');
    expect(writes).toEqual([]);
    await dialog.getByRole('button', { name: 'Keep it', exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'open' });
  } finally {
    saving.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('Discard does not interrupt typing to ask about a late selection', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.day, '50.00');
  await expect(f.posting).toBeEnabled();
  const saving = await holdFirst(page, sessionPath, 'PATCH');
  try {
    await f.posting.click();
    await saving.arrived;
    await f.back.click();
    const discard = f.row(f.day).getByRole('button', { name: 'Discard', exact: true });
    await discard.click();
    const balance = page.getByLabel('Statement ending balance', { exact: true });
    await balance.fill('12');
    saving.release();
    await expect(f.row(f.day)).toContainText('1 posting selected');
    await expect(discard).toBeEnabled();
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    await expect(balance).toBeFocused();
    await discard.click();
    await expect(page.getByRole('alertdialog')).toContainText('1 selected posting will be cleared');
    expect(await apiJSON(page, 'GET', sessionPath)).toMatchObject({ status: 'open' });
  } finally {
    saving.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('Resume does not open a session that became stale after the list loaded', async ({ page }) => {
  const f = await fixture(page);
  await f.startElsewhere(f.day, '5000');
  const earlier = await f.startElsewhere(f.earlierDay, '0');
  await page.goto(f.url);
  const resume = f.row(f.day).getByRole('button', { name: 'Resume', exact: true });
  await expect(resume).toBeEnabled();
  await apiJSON(page, 'POST', `/api/v1/reconciliations/${earlier.id}/finish`, f.csrfToken, { change_reason: 'finished elsewhere' });
  await resume.click();
  await expect(page.getByRole('status').filter({ hasText: "wasn't opened" })).toBeFocused();
  await expect(f.sessionTitle).toHaveCount(0);
  await expect(f.row(f.day)).toContainText('Discard it and start a new one');
  await expect(resume).toHaveCount(0);
});

test('Return keeps a stale session closed, and voiding the later statement brings it back', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.earlierDay, '0.00');
  const reason = page.getByLabel('Reason', { exact: true });
  await reason.fill('Verified the earlier statement');
  const finishing = await holdFirst(page, `${sessionPath}/finish`, 'POST', 'abort');
  await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
  await finishing.arrived;
  await f.back.click();
  finishing.release();
  const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
  await expect(back).toBeVisible();
  const later = await f.startElsewhere(f.day, '0');
  await apiJSON(page, 'PATCH', `/api/v1/reconciliations/${later.id}`, f.csrfToken, { posting_version_ids: [], change_reason: 'none' });
  await apiJSON(page, 'POST', `/api/v1/reconciliations/${later.id}/finish`, f.csrfToken, { change_reason: 'finished elsewhere' });

  await back.click();
  await expect(page.getByRole('status').filter({ hasText: "wasn't opened" })).toBeFocused();
  await expect(f.sessionTitle).toHaveCount(0);
  await expect(back).toHaveCount(0);
  await expect(f.row(f.earlierDay)).toContainText(`A statement dated ${mediumDate(f.day)} is already reconciled`);

  const [checkpoint] = (await f.checkpoints()) as Array<{ id: number }>;
  await apiJSON(page, 'POST', `/api/v1/reconciliation-checkpoints/${checkpoint.id}/void`, f.csrfToken, { change_reason: 'wrong statement' });
  await page.goto(f.url);
  await f.row(f.earlierDay).getByRole('button', { name: 'Resume', exact: true }).click();
  await expect(f.sessionTitle).toBeFocused();
});

test('a delayed Return does not put a session discarded meanwhile back in the list', async ({ page }) => {
  const f = await fixture(page);
  await page.goto(f.url);
  const sessionPath = await f.start(f.earlierDay, '0.00');
  await page.getByLabel('Reason', { exact: true }).fill('Verified the earlier statement');
  const finishing = await holdFirst(page, `${sessionPath}/finish`, 'POST', 'abort');
  await page.getByRole('button', { name: 'Finish reconciliation', exact: true }).click();
  await finishing.arrived;
  await f.startElsewhere(f.day, '5000');
  await f.back.click();
  finishing.release();
  const back = page.getByRole('button', { name: 'Return to reconciliation', exact: true });
  await expect(back).toBeVisible();

  const reading = await holdFirst(page, sessionPath, 'GET');
  try {
    await back.click();
    await reading.arrived;
    await f.row(f.day).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(f.row(f.day)).toHaveCount(0);
    reading.release();
    // Return's read has ended; the Discard superseded it.
    await expect(back).toBeVisible();
    await expect(f.row(f.earlierDay)).toBeVisible();
    await expect(f.row(f.day)).toHaveCount(0);
    await expect(f.sessionTitle).toHaveCount(0);
  } finally {
    reading.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('discarding the only session in a currency still announces the result', async ({ page }) => {
  const f = await fixture(page);
  const euro = await ensureCurrency(page, f.csrfToken, 'EUR', 'Euro');
  const session = await f.startElsewhere(f.day, '700', euro);
  await page.goto(f.url);
  await page.getByLabel('Currency', { exact: true }).selectOption({ label: 'EUR' });
  await f.row(f.day).getByRole('button', { name: 'Discard', exact: true }).click();
  const outcome = page.getByRole('status').filter({ hasText: 'Discarded reconciliation' });
  await expect(outcome).toContainText(mediumDate(f.day));
  await expect(outcome).toBeFocused();
  await expect(f.list).toHaveCount(0);
  expect(await apiJSON(page, 'GET', `/api/v1/reconciliations/${session.id}`)).toMatchObject({ status: 'voided' });
});

test('the first account lookup shows the list loading', async ({ page }) => {
  const f = await fixture(page);
  await f.startElsewhere(f.day, '5000');
  const held = await holdFirst(page, f.lookupPath, 'GET');
  try {
    await page.goto(f.url);
    await held.arrived;
    await expect(f.list.getByRole('status')).toHaveText('Loading unfinished reconciliations…');
    held.release();
    await expect(f.row(f.day)).toBeVisible();
    await expect(f.list.getByRole('status')).toHaveCount(0);
  } finally {
    held.release();
    await page.unrouteAll({ behavior: 'wait' });
  }
});
