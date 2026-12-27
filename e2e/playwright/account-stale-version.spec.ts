import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { expectNoAccessibilityViolations } from './support/a11y';
import { apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

// https://github.com/Rekenraam/rekenraam/issues/155. The account editor sends
// the whole account and the lifecycle commands act on the account shown, so
// each names the version it was read at. A change made elsewhere meanwhile
// (through the API here) is never overwritten without a word.

type Account = { id: number; version_id: number; name: string; status: string; number_last4?: string; parent_account_id?: number; institution_id?: number };

const readAccount = (page: Page, id: number) => apiJSON<Account>(page, 'GET', `/api/v1/accounts/${id}`);

const changeElsewhere = (page: Page, csrfToken: string, id: number, currencyID: number, fields: object) =>
  apiJSON<Account>(page, 'PATCH', `/api/v1/accounts/${id}`, csrfToken, {
    account_class: 'asset', account_kind: 'checking', default_commodity_id: currencyID, ...fields
  });

// By its heading: the Save button changes its name while a save is running, so
// a form found by that button looks closed before the save has finished.
const editorForm = (page: Page) => page.locator('form').filter({ has: page.getByRole('heading', { name: 'Edit account' }) });

async function openEditor(page: Page, name: string) {
  await page.goto('/app/ledger');
  await page.getByRole('button', { name: `Edit ${name}`, exact: true }).click();
  const form = editorForm(page);
  await form.locator('summary').click();
  return form;
}

for (const theme of ['light', 'dark'] as const) {
  test(`an account changed elsewhere is not overwritten by an open editor on a phone (${theme})`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const { csrfToken, currencyID } = await readyForLedger(page);
    await page.evaluate((value) => localStorage.setItem('rekenraam-theme', value), theme);
    const suffix = `${theme} ${Date.now()}`;
    const account = await createCashAccount(page, csrfToken, `Opened ${suffix}`, currencyID);

    const form = await openEditor(page, `Opened ${suffix}`);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);

    // Another tab renames the account and moves it under a parent this page
    // has never listed.
    const bank = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/institutions', csrfToken, { name: `Bank ${suffix}`, kind: 'bank' });
    const parent = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/accounts', csrfToken, {
      name: `Parent ${suffix}`, account_class: 'asset', account_kind: 'checking', default_commodity_id: currencyID, institution_id: bank.id
    });
    const elsewhere = await changeElsewhere(page, csrfToken, account.id, currencyID, { name: `Renamed ${suffix}`, parent_account_id: parent.id });

    // This tab only adds the number hint, but its form restates the old name.
    await form.getByLabel('Number hint').fill('4321');
    await form.getByRole('button', { name: 'Save account' }).click();
    const notice = form.getByRole('alert');
    await expect(notice).toContainText('This account has changed since you opened it, so this save was not applied.');
    await expect(notice).toBeInViewport();
    await expect(form.getByLabel('Number hint')).toHaveValue('4321');
    await expect(form.getByLabel('Name', { exact: true })).toHaveValue(`Opened ${suffix}`);
    expect(await readAccount(page, account.id)).toEqual(elsewhere);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await expectNoAccessibilityViolations(page, `stale account notice ${theme}`);

    // Saving again changes nothing: the older copy is never sent as current.
    await form.getByRole('button', { name: 'Save account' }).click();
    await expect(form.getByRole('button', { name: 'Save account' })).toBeEnabled();
    await expect(notice).toBeVisible();
    expect(await readAccount(page, account.id)).toEqual(elsewhere);

    // A failed load keeps what was entered.
    await page.route('**/api/v1/currencies', (route) => route.fulfill({ status: 503, json: { error: { code: 'RESOURCE_BUSY', message: 'busy' } } }));
    await notice.getByRole('button', { name: 'Load the current account' }).click();
    await expect(form.getByRole('alert').filter({ hasNotText: 'so this save was not applied' })).toBeVisible();
    await expect(form.getByLabel('Number hint')).toHaveValue('4321');
    await page.unroute('**/api/v1/currencies');

    await form.getByRole('button', { name: 'Load the current account' }).click();
    await expect(form.getByLabel('Name', { exact: true })).toHaveValue(`Renamed ${suffix}`);
    await expect(form.getByLabel('Name', { exact: true })).toBeFocused();
    await expect(form.getByRole('alert')).toHaveCount(0);
    await expect(form.getByLabel('Number hint')).toHaveValue('');
    await expect(form.getByLabel(/^Parent/).locator('option:checked')).toContainText(`Parent ${suffix}`);

    await form.getByLabel('Number hint').fill('4321');
    await form.getByRole('button', { name: 'Save account' }).click();
    await expect(form).toHaveCount(0);
    expect(await readAccount(page, account.id)).toMatchObject({
      name: `Renamed ${suffix}`, number_last4: '4321', parent_account_id: parent.id, institution_id: bank.id
    });
  });
}

test('an account save whose answer was lost is recognised, not reported as another change', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const account = await createCashAccount(page, csrfToken, `Lost ${suffix}`, currencyID);
  const form = await openEditor(page, `Lost ${suffix}`);
  await form.getByLabel('Name', { exact: true }).fill(`Lost renamed ${suffix}`);

  // The server applies the save, but its answer never arrives.
  const path = `**/api/v1/accounts/${account.id}`;
  await page.route(path, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    await route.fetch();
    await route.abort();
  });
  await form.getByRole('button', { name: 'Save account' }).click();
  await expect(form.getByRole('alert')).toBeVisible();
  await page.unroute(path);
  const applied = await readAccount(page, account.id);
  expect(applied.name).toBe(`Lost renamed ${suffix}`);

  // The form changed since, so it goes on from its own save.
  await form.getByLabel('Number hint').fill('4321');
  await form.getByRole('button', { name: 'Save account' }).click();
  await expect(form).toHaveCount(0);
  expect(await readAccount(page, account.id)).toMatchObject({ name: `Lost renamed ${suffix}`, number_last4: '4321' });
});

// PR 315 review: one editor stayed mounted while the owner moved on to another
// record, so an answer for the first one landed in the second one's form.
test('a late answer for one account leaves the form opened after it alone', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const first = await createCashAccount(page, csrfToken, `First ${suffix}`, currencyID);
  const second = await createCashAccount(page, csrfToken, `Second ${suffix}`, currencyID);
  const firstPath = `**/api/v1/accounts/${first.id}`;
  const name = editorForm(page).getByLabel('Name', { exact: true });
  const openSecond = async (typed: string) => {
    await page.getByRole('button', { name: `Edit Second ${suffix}`, exact: true }).click();
    await expect(name).toHaveValue(`Second ${suffix}`);
    // The first account's notice does not follow it.
    await expect(editorForm(page).getByRole('alert')).toHaveCount(0);
    await name.fill(typed);
  };
  /** Holds the first account's next answer to `method` until released. */
  const hold = async (method: string) => {
    let release!: () => void;
    const released = new Promise<void>((resolve) => { release = resolve; });
    await page.route(firstPath, async (route) => {
      if (route.request().method() !== method) return route.fallback();
      const response = await route.fetch();
      await released;
      await route.fulfill({ response });
    });
    return release;
  };
  const listRefreshed = () => page.waitForResponse((response) => new URL(response.url()).pathname === '/api/v1/ledger/overview');

  // Loading the current account.
  let form = await openEditor(page, `First ${suffix}`);
  await changeElsewhere(page, csrfToken, first.id, currencyID, { name: `First renamed ${suffix}` });
  await form.getByRole('button', { name: 'Save account' }).click();
  let release = await hold('GET');
  await form.getByRole('button', { name: 'Load the current account' }).click();
  await openSecond('Typed during the load');
  let refreshed = listRefreshed();
  release();
  await (await refreshed).finished();
  await expect(page.getByRole('button', { name: `Edit First renamed ${suffix}`, exact: true })).toBeVisible();
  await expect(name).toHaveValue('Typed during the load');
  await page.unroute(firstPath);

  // Saving.
  form = await openEditor(page, `First renamed ${suffix}`);
  await form.getByLabel('Name', { exact: true }).fill(`First saved ${suffix}`);
  release = await hold('PATCH');
  await form.getByRole('button', { name: 'Save account' }).click();
  await openSecond('Typed during the save');
  release();
  await expect(page.getByRole('button', { name: `Edit First saved ${suffix}`, exact: true })).toBeVisible();
  await expect(name).toHaveValue('Typed during the save');
  await page.unroute(firstPath);
  expect((await readAccount(page, second.id)).name).toBe(`Second ${suffix}`);
});

test('a late save of one institution leaves the form opened after it alone', async ({ page }) => {
  const { csrfToken } = await readyForLedger(page);
  const suffix = Date.now();
  const create = (name: string) => apiJSON<{ id: number }>(page, 'POST', '/api/v1/institutions', csrfToken, { name, kind: 'bank' });
  const first = await create(`First bank ${suffix}`);
  await create(`Second bank ${suffix}`);
  await page.goto('/app/ledger');
  const form = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Edit institution' }) });
  const name = form.getByLabel('Name', { exact: true });
  await page.getByRole('button', { name: `Edit First bank ${suffix}`, exact: true }).click();
  await name.fill(`First bank saved ${suffix}`);

  let release!: () => void;
  const released = new Promise<void>((resolve) => { release = resolve; });
  await page.route(`**/api/v1/institutions/${first.id}`, async (route) => {
    const response = await route.fetch();
    await released;
    await route.fulfill({ response });
  });
  await form.getByRole('button', { name: 'Save institution' }).click();
  await page.getByRole('button', { name: `Edit Second bank ${suffix}`, exact: true }).click();
  await expect(name).toHaveValue(`Second bank ${suffix}`);
  await name.fill('Typed during the save');
  release();
  await expect(page.getByRole('button', { name: `Edit First bank saved ${suffix}`, exact: true })).toBeVisible();
  await expect(name).toHaveValue('Typed during the save');
});

// PR 315 review: the refusal was set in a form that was no longer there.
test('a save refused after its form was left is reported on the page', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const first = await createCashAccount(page, csrfToken, `Left ${suffix}`, currencyID);
  await createCashAccount(page, csrfToken, `Next ${suffix}`, currencyID);
  const bank = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/institutions', csrfToken, { name: `Left bank ${suffix}`, kind: 'bank' });
  const name = editorForm(page).getByLabel('Name', { exact: true });
  const notice = (text: string) => page.getByRole('alert').filter({ hasText: text });
  /** Holds the next PATCH, then answers it as the server did, or not at all. */
  const holdSave = async (path: string, answered: boolean) => {
    let release!: () => void;
    const released = new Promise<void>((resolve) => { release = resolve; });
    await page.route(path, async (route) => {
      if (route.request().method() !== 'PATCH') return route.fallback();
      const response = answered ? await route.fetch() : null;
      await released;
      await (response ? route.fulfill({ response }) : route.abort());
    });
    return release;
  };

  const form = await openEditor(page, `Left ${suffix}`);
  await changeElsewhere(page, csrfToken, first.id, currencyID, { name: `Left renamed ${suffix}` });
  await name.fill('Refused name');
  const refuse = await holdSave(`**/api/v1/accounts/${first.id}`, true);
  await form.getByRole('button', { name: 'Save account' }).click();
  await page.getByRole('button', { name: `Edit Next ${suffix}`, exact: true }).click();
  await expect(name).toHaveValue(`Next ${suffix}`);
  await name.fill('Typed meanwhile');
  refuse();
  const refused = notice(`“Left ${suffix}” was not saved.`);
  await expect(refused).toContainText('This account has changed since this page loaded it');
  await expect(name).toHaveValue('Typed meanwhile');
  // The list shows the account as it is now, ready to be opened again.
  await expect(page.getByRole('button', { name: `Edit Left renamed ${suffix}`, exact: true })).toBeVisible();

  // A form closed with Cancel, and an institution. Its connection is lost, so
  // the page does not claim that nothing was saved.
  await editorForm(page).getByRole('button', { name: 'Cancel' }).last().click();
  await page.getByRole('button', { name: `Edit Left bank ${suffix}`, exact: true }).click();
  const bankForm = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Edit institution' }) });
  await bankForm.getByLabel('Name', { exact: true }).fill('Lost name');
  const lose = await holdSave(`**/api/v1/institutions/${bank.id}`, false);
  await bankForm.getByRole('button', { name: 'Save institution' }).click();
  await bankForm.getByRole('button', { name: 'Cancel' }).last().click();
  await expect(bankForm).toBeHidden();
  lose();
  await expect(notice(`“Left bank ${suffix}” may not have been saved.`)).toBeVisible();
  await expect(refused).toBeVisible();
  await expectNoAccessibilityViolations(page, 'left save notices');

  await page.getByRole('button', { name: `Dismiss the message about “Left ${suffix}”` }).click();
  await expect(refused).toBeHidden();
  await expect(notice('may not have been saved')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add account' })).toBeFocused();
});

// PR 315 review: every opening got a new form, the one already open included.
test('opening a form that is already open keeps what was typed in it', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  await createCashAccount(page, csrfToken, `Kept ${suffix}`, currencyID);
  await apiJSON(page, 'POST', '/api/v1/institutions', csrfToken, { name: `Kept bank ${suffix}`, kind: 'bank' });
  await page.goto('/app/ledger');
  const name = page.locator('form').getByLabel('Name', { exact: true });
  for (const button of ['Add account', 'Add institution', `Edit Kept ${suffix}`, `Edit Kept bank ${suffix}`]) {
    const open = page.getByRole('button', { name: button, exact: true });
    await open.click();
    // The previous form's text is gone: this is a different form.
    await expect(name).not.toHaveValue('Typed so far');
    await name.fill('Typed so far');
    await open.click();
    await expect(name).toHaveValue('Typed so far');
  }
});

// The editor offers no archived parent, so the one the loaded account has is
// missing from its choices. Missing is not removed: a save must not take the
// account out from under it.
test('loading an account archived elsewhere keeps its archived parent', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const parent = await createCashAccount(page, csrfToken, `Old parent ${suffix}`, currencyID);
  const child = await createCashAccount(page, csrfToken, `Old child ${suffix}`, currencyID);
  await changeElsewhere(page, csrfToken, child.id, currencyID, { name: `Old child ${suffix}`, parent_account_id: parent.id });
  const form = await openEditor(page, `Old child ${suffix}`);
  for (const account of [child, parent]) {
    await apiJSON(page, 'POST', `/api/v1/accounts/${account.id}/close`, csrfToken, {});
    await apiJSON(page, 'POST', `/api/v1/accounts/${account.id}/archive`, csrfToken, {});
  }
  await form.getByRole('button', { name: 'Save account' }).click();
  await form.getByRole('button', { name: 'Load the current account' }).click();
  await expect(form.getByRole('alert')).toHaveCount(0);
  await expect(form.getByLabel('Name', { exact: true })).toBeFocused();

  const answered = page.waitForResponse((response) => response.request().method() === 'PATCH');
  await form.getByRole('button', { name: 'Save account' }).click();
  const response = await answered;
  expect(response.request().postDataJSON()).toMatchObject({ parent_account_id: parent.id });
  // The server refuses any archived parent, a kept one included, until
  // https://github.com/Rekenraam/rekenraam/issues/54 changes that.
  expect(response.status()).toBe(400);
  expect(await readAccount(page, child.id)).toMatchObject({ status: 'archived', parent_account_id: parent.id });
});

test('an account deleted elsewhere is reported in its open editor', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const name = `Deleted elsewhere ${Date.now()}`;
  const account = await createCashAccount(page, csrfToken, name, currencyID);
  const form = await openEditor(page, name);
  await apiJSON(page, 'DELETE', `/api/v1/accounts/${account.id}`, csrfToken, undefined, [204]);
  await form.getByRole('button', { name: 'Save account' }).click();
  await expect(form.getByRole('alert')).toContainText('This account no longer exists.');
  await expect(form.getByRole('button', { name: 'Load the current account' })).toHaveCount(0);
  // PR 315 review: the list went on offering it.
  await expect(page.getByRole('button', { name: `Edit ${name}`, exact: true })).toHaveCount(0);
});

test('an account deleted before the current one is loaded leaves the list', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const name = `Deleted before load ${Date.now()}`;
  const account = await createCashAccount(page, csrfToken, name, currencyID);
  const form = await openEditor(page, name);
  await changeElsewhere(page, csrfToken, account.id, currencyID, { name: `${name} renamed` });
  await form.getByRole('button', { name: 'Save account' }).click();
  await expect(form.getByRole('alert')).toContainText('This account has changed since you opened it');
  await apiJSON(page, 'DELETE', `/api/v1/accounts/${account.id}`, csrfToken, undefined, [204]);
  await expect(page.getByRole('button', { name: `Edit ${name}`, exact: true })).toHaveCount(1);
  await form.getByRole('button', { name: 'Load the current account' }).click();
  await expect(form.getByRole('alert')).toContainText('This account no longer exists.');
  await expect(page.getByRole('button', { name: `Edit ${name}`, exact: true })).toHaveCount(0);
});

test('a refused value is explained without the form that held it', async ({ page }) => {
  await readyForLedger(page);
  await page.goto('/app/ledger');
  let refuse!: () => void;
  const released = new Promise<void>((resolve) => { refuse = resolve; });
  await page.route('**/api/v1/accounts', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    await released;
    await route.fulfill({ status: 400, json: { error: { code: 'VALIDATION_FAILED', message: 'refused' } } });
  });
  await page.getByRole('button', { name: 'Add account' }).click();
  const form = page.locator('form').filter({ has: page.getByLabel('Name', { exact: true }) });
  await form.getByLabel('Name', { exact: true }).fill('Never saved');
  const sent = page.waitForRequest((request) => request.method() === 'POST' && new URL(request.url()).pathname === '/api/v1/accounts');
  await form.locator('button[type="submit"]').click();
  await sent;
  await form.getByRole('button', { name: 'Cancel' }).last().click();
  refuse();
  const notice = page.getByRole('alert').filter({ hasText: '“Never saved” was not saved.' });
  await expect(notice).toContainText('Some of the values were not accepted.');
  await expect(notice).not.toContainText('highlighted');
});

test('closing an account that changed elsewhere asks again with the account as it is now', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const listed = await createCashAccount(page, csrfToken, `Listed ${suffix}`, currencyID);
  const registered = await createCashAccount(page, csrfToken, `Registered ${suffix}`, currencyID);
  const refusal = 'This account has changed since this page loaded it, so nothing was changed.';

  // From the Ledger list.
  await page.goto('/app/ledger');
  await expect(page.getByRole('button', { name: `Close Listed ${suffix}`, exact: true })).toBeVisible();
  await changeElsewhere(page, csrfToken, listed.id, currencyID, { name: `Listed renamed ${suffix}` });
  await page.getByRole('button', { name: `Close Listed ${suffix}`, exact: true }).click();
  await expect(page.getByRole('alert')).toContainText(refusal);
  expect(await readAccount(page, listed.id)).toMatchObject({ status: 'active', name: `Listed renamed ${suffix}` });
  await page.getByRole('button', { name: `Close Listed renamed ${suffix}`, exact: true }).click();
  await expect.poll(async () => (await readAccount(page, listed.id)).status).toBe('closed');
  await expect(page.getByRole('alert')).toHaveCount(0);

  // From the account's own register, through every command.
  await page.goto(`/app/ledger/accounts/${registered.id}/register`);
  const actions = page.getByRole('region', { name: 'Account actions', exact: true });
  await actions.locator('summary').click();
  await expect(actions.getByRole('button', { name: `Close Registered ${suffix}`, exact: true })).toBeEnabled();
  let shown = `Registered ${suffix}`;
  for (const [command, status] of [['Close', 'closed'], ['Archive', 'archived'], ['Restore', 'closed'], ['Reopen', 'active']] as const) {
    const renamed = `${command} race ${suffix}`;
    // The page has read the account since the last command. The server records
    // a command first, so a rename made sooner could already be in that read.
    await expect(actions.getByRole('button', { name: `${command} ${shown}`, exact: true })).toBeEnabled();
    await changeElsewhere(page, csrfToken, registered.id, currencyID, { name: renamed });
    const before = await readAccount(page, registered.id);
    await actions.getByRole('button', { name: `${command} ${shown}`, exact: true }).click();
    await expect(actions.getByRole('alert')).toContainText(refusal);
    expect(await readAccount(page, registered.id)).toEqual(before);
    await actions.getByRole('button', { name: `${command} ${renamed}`, exact: true }).click();
    await expect.poll(async () => readAccount(page, registered.id)).toMatchObject({ status, name: renamed });
    await expect(actions.getByRole('alert')).toHaveCount(0);
    shown = renamed;
  }
});
