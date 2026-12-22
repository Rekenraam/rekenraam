import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

type Stored = { version_id: number; payee_id?: number | null; payee_name?: string | null };

// https://github.com/Rekenraam/rekenraam/issues/66: an unrelated edit keeps a
// transaction's payee link and recorded name after the payee is renamed, even
// when another payee now has that name; Unlink payee drops the link and keeps
// the name as text.
test('an edit keeps a renamed payee until the owner unlinks it', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const description = `Renamed payee lunch ${suffix}`;
  const payeeName = `Renamed payee shop ${suffix}`;
  const account = await createCashAccount(page, csrfToken, `Renamed payee wallet ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Renamed payee meals ${suffix}`, category_type: 'expense'
  });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: payeeName });
  const today = todayISO();
  const created = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today, status: 'posted', description, payee_id: payee.id,
    journal_entries: [{ entry_date: today, postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '-1250', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '1250', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'PATCH', `/api/v1/payees/${payee.id}`, csrfToken, { name: `${payeeName} BV` });
  // A new payee with the old name must not take the link over.
  await apiJSON(page, 'POST', '/api/v1/payees', csrfToken, { name: payeeName });

  const read = () => apiJSON<Stored>(page, 'GET', `/api/v1/transactions/${created.id}`);
  const edit = page.getByRole('complementary', { name: 'Actions' });
  const save = async () => {
    const before = (await read()).version_id;
    await edit.getByRole('button', { name: 'Save transaction' }).click();
    await expect.poll(async () => (await read()).version_id).not.toBe(before);
  };
  // Through the owned link, never by scanning the shared worker book's list
  // (bug class 67).
  const open = async () => {
    await page.goto(`/app/ledger/transactions?transaction_id=${created.id}`);
    await edit.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(edit.getByRole('heading', { name: 'Edit transaction' })).toBeVisible();
  };

  // A description-only edit keeps the link and its recorded name.
  await open();
  await expect(edit.getByRole('combobox', { name: 'Payee' })).toHaveValue(payeeName);
  await edit.getByLabel('Description').fill(`${description} edited`);
  await save();
  let stored = await read();
  expect(stored.payee_id).toBe(payee.id);
  expect(stored.payee_name).toBe(payeeName);

  // Retyping the recorded name with other capitals and spacing is not a new
  // payee: the namesake is not linked, and the server keeps the
  // link and its spelling (PR #111 review).
  await open();
  const payeeField = edit.getByRole('combobox', { name: 'Payee' });
  await payeeField.fill(` ${payeeName.toLowerCase().replace(' ', '  ')} `);
  await save();
  stored = await read();
  expect(stored.payee_id).toBe(payee.id);
  expect(stored.payee_name).toBe(payeeName);

  // Unlinking keeps the name as text, and editing the text afterwards still
  // saves text: the namesake is never linked unless the owner picks it.
  await open();
  await edit.getByRole('button', { name: 'Unlink payee' }).click();
  await expect(edit.getByText('Saves as text, not linked to a payee.')).toBeVisible();
  await expect(payeeField).toHaveValue(payeeName);
  await payeeField.fill(payeeName.toUpperCase());
  await expect(edit.getByText('Saves as text, not linked to a payee.')).toBeVisible();
  await save();
  stored = await read();
  expect(stored.payee_id ?? null).toBeNull();
  expect(stored.payee_name).toBe(payeeName.toUpperCase());

  // An unrelated save of the unlinked transaction keeps its text unlinked.
  await open();
  await edit.getByLabel('Description').fill(`${description} again`);
  await save();
  stored = await read();
  expect(stored.payee_id ?? null).toBeNull();
  expect(stored.payee_name).toBe(payeeName.toUpperCase());

  // With no link left, the editor offers nothing to unlink.
  await open();
  await expect(edit.getByRole('button', { name: 'Unlink payee' })).toHaveCount(0);
});

// PR #111 review: the editor's name comparison must be the server's, or a
// retype the server would keep looks new and links a namesake. A
// browser lowercases İ to "i̇" and the server to "i"; String.prototype.trim
// strips U+FEFF, which the server keeps.
for (const { label, saved, namesake, typed } of [
  { label: 'a Unicode case change', saved: 'İstanbul Shop', namesake: 'istanbul shop', typed: 'istanbul shop' },
  { label: 'a trailing byte-order mark', saved: 'Kiosk\uFEFF', namesake: 'Kiosk', typed: 'kiosk\uFEFF' }
]) {
  test(`a retype across ${label} keeps the renamed payee`, async ({ page }) => {
    const { csrfToken, currencyID } = await readyForLedger(page);
    const suffix = Date.now();
    // The suffix goes first so a trailing character stays trailing.
    const payeeName = `${suffix} ${saved}`;
    const account = await createCashAccount(page, csrfToken, `Retype payee wallet ${suffix}`, currencyID);
    const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
      name: `Retype payee meals ${suffix}`, category_type: 'expense'
    });
    const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: payeeName });
    const today = todayISO();
    const created = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
      transaction_date: today, status: 'posted', description: `Retype payee lunch ${suffix}`, payee_id: payee.id,
      journal_entries: [{ entry_date: today, postings: [
        { account_id: account.id, commodity_id: currencyID, quantity_value: '-990', quantity_scale: 2 },
        { account_id: category.id, commodity_id: currencyID, quantity_value: '990', quantity_scale: 2 }
      ] }]
    });
    await apiJSON(page, 'PATCH', `/api/v1/payees/${payee.id}`, csrfToken, { name: `${suffix} renamed shop` });
    const other = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: `${suffix} ${namesake}` });
    expect(other.id).not.toBe(payee.id);

    const read = () => apiJSON<Stored>(page, 'GET', `/api/v1/transactions/${created.id}`);
    const before = (await read()).version_id;
    await page.goto(`/app/ledger/transactions?transaction_id=${created.id}`);
    const edit = page.getByRole('complementary', { name: 'Actions' });
    await edit.getByRole('button', { name: 'Edit', exact: true }).click();
    await edit.getByRole('combobox', { name: 'Payee' }).fill(`${suffix} ${typed}`);
    await edit.getByRole('button', { name: 'Save transaction' }).click();
    await expect.poll(async () => (await read()).version_id).not.toBe(before);
    const stored = await read();
    expect(stored.payee_id).toBe(payee.id);
    expect(stored.payee_name).toBe(payeeName);
  });
}

// https://github.com/Rekenraam/rekenraam/issues/185: a correction whose
// original names a payee was refused once that payee was archived (#110).
// Payees have no archive now: the correction keeps the link under the payee's
// current name, and the original keeps its link and recorded name.
test('a correction keeps the payee link of the original', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const oldName = `Corrected shop ${suffix}`;
  const newName = `Corrected shop BV ${suffix}`;
  const account = await createCashAccount(page, csrfToken, `Corrected payee wallet ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Corrected payee meals ${suffix}`, category_type: 'expense'
  });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: oldName });
  const today = todayISO();
  const original = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today, status: 'posted', description: `Corrected payee lunch ${suffix}`, payee_id: payee.id,
    journal_entries: [{ entry_date: today, postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '-1250', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '1250', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'PATCH', `/api/v1/payees/${payee.id}`, csrfToken, { name: newName });

  // Through the owned link, never by scanning the shared worker book's list
  // (bug class 67).
  await page.goto(`/app/ledger/transactions?transaction_id=${original.id}`);
  const actions = page.getByRole('complementary', { name: 'Actions' });
  await actions.getByRole('button', { name: 'Create correction', exact: true }).click();
  await expect(actions.getByRole('heading', { name: 'Create correction', exact: true })).toBeVisible();
  const saved = page.waitForResponse((response) =>
    new URL(response.url()).pathname === `/api/v1/transactions/${original.id}/correct` && response.request().method() === 'POST'
  );
  await actions.getByLabel('Description').fill(`Corrected payee dinner ${suffix}`);
  await actions.getByRole('button', { name: 'Save transaction' }).click();
  const response = await saved;
  expect(response.status()).toBe(201);
  const correction = await response.json() as { id: number };

  const read = (id: number) => apiJSON<Stored>(page, 'GET', `/api/v1/transactions/${id}`);
  expect(await read(correction.id)).toMatchObject({ payee_id: payee.id, payee_name: newName });
  expect(await read(original.id)).toMatchObject({ payee_id: payee.id, payee_name: oldName });

  // Both survive a reload, each under the name it recorded.
  for (const [id, name] of [[correction.id, newName], [original.id, oldName]] as const) {
    await page.goto(`/app/ledger/transactions?transaction_id=${id}`);
    await page.reload();
    await actions.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(actions.getByRole('combobox', { name: 'Payee' })).toHaveValue(name);
  }
});
