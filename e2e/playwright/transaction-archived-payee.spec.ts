import { expect, test } from './support/fixtures';
import { apiJSON } from './support/api';
import { todayISO } from './support/dates';
import { createCashAccount, readyForLedger } from './support/ledger';

type Stored = { version_id: number; payee_id?: number | null; payee_name?: string | null };

// https://github.com/Rekenraam/rekenraam/issues/66: archiving a payee stops
// new links, not edits of a transaction that already has one. An unrelated
// edit keeps the link and the recorded name, even when an active payee now
// has that name; Unlink payee drops the link and keeps the name as text.
test('an edit keeps an archived payee until the owner unlinks it', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const description = `Archived payee lunch ${suffix}`;
  const payeeName = `Archived payee shop ${suffix}`;
  const account = await createCashAccount(page, csrfToken, `Archived payee wallet ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Archived payee meals ${suffix}`, category_type: 'expense'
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
  await apiJSON(page, 'POST', `/api/v1/payees/${payee.id}/archive`, csrfToken, { change_reason: 'shop closed' });
  // An active payee with the same name must not take the link over.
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

  // A description-only edit keeps the archived link and its name.
  await open();
  await expect(edit.getByRole('combobox', { name: 'Payee' })).toHaveValue(payeeName);
  await edit.getByLabel('Description').fill(`${description} edited`);
  await save();
  let stored = await read();
  expect(stored.payee_id).toBe(payee.id);
  expect(stored.payee_name).toBe(payeeName);

  // Retyping the recorded name with other capitals and spacing is not a new
  // payee: the active namesake is not linked, and the server keeps the
  // archived link and its spelling (PR #111 review).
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

// PR #111 review: the editor's name comparison must be the server's. A
// browser lowercases İ to "i̇" and the server to "i", so retyping an archived
// "İstanbul Shop" as "istanbul shop" looked like a new name and linked the
// active namesake the server would never have chosen.
test('a lowercase retype across a Unicode case change keeps the archived payee', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  const payeeName = `İstanbul Shop ${suffix}`;
  const account = await createCashAccount(page, csrfToken, `Unicode payee wallet ${suffix}`, currencyID);
  const category = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/categories', csrfToken, {
    name: `Unicode payee meals ${suffix}`, category_type: 'expense'
  });
  const payee = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: payeeName });
  const today = todayISO();
  const created = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: today, status: 'posted', description: `Unicode payee lunch ${suffix}`, payee_id: payee.id,
    journal_entries: [{ entry_date: today, postings: [
      { account_id: account.id, commodity_id: currencyID, quantity_value: '-990', quantity_scale: 2 },
      { account_id: category.id, commodity_id: currencyID, quantity_value: '990', quantity_scale: 2 }
    ] }]
  });
  await apiJSON(page, 'POST', `/api/v1/payees/${payee.id}/archive`, csrfToken, { change_reason: 'shop closed' });
  const namesake = await apiJSON<{ id: number }>(page, 'POST', '/api/v1/payees', csrfToken, { name: `istanbul shop ${suffix}` });
  expect(namesake.id).not.toBe(payee.id);

  const read = () => apiJSON<Stored>(page, 'GET', `/api/v1/transactions/${created.id}`);
  const before = (await read()).version_id;
  await page.goto(`/app/ledger/transactions?transaction_id=${created.id}`);
  const edit = page.getByRole('complementary', { name: 'Actions' });
  await edit.getByRole('button', { name: 'Edit', exact: true }).click();
  await edit.getByRole('combobox', { name: 'Payee' }).fill(`istanbul shop ${suffix}`);
  await edit.getByRole('button', { name: 'Save transaction' }).click();
  await expect.poll(async () => (await read()).version_id).not.toBe(before);
  const stored = await read();
  expect(stored.payee_id).toBe(payee.id);
  expect(stored.payee_name).toBe(payeeName);
});
