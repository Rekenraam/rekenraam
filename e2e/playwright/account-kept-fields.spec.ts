import { expect, test } from './support/fixtures';
import { apiExactText, apiJSON } from './support/api';
import { createCashAccount, readyForLedger } from './support/ledger';

// https://github.com/Rekenraam/rekenraam/issues/314. The account editor shows
// none of these four fields, so a save must leave them as they are.
test('renaming an account in the browser keeps the fields its form does not show', async ({ page }) => {
  const { csrfToken, currencyID } = await readyForLedger(page);
  const suffix = Date.now();
  // Written out: a JavaScript number would already have rounded this integer.
  const metadata = '{"ref":9007199254740993}';
  const account: { id: number } = JSON.parse(await apiExactText(page, 'POST', '/api/v1/accounts', csrfToken,
    `{"name":"Kept ${suffix}","account_class":"asset","account_kind":"checking","default_commodity_id":${currencyID},"opened_on":"2020-01-01",
      "quantity_scale_override":2,"external_ref_hint":"broker-7","cost_basis_method":"average_cost","metadata":${metadata}}`));
  const other = await createCashAccount(page, csrfToken, `Other ${suffix}`, currencyID, '2020-01-01');
  // A posting locks the account's structure, and the scale is part of it.
  await apiJSON(page, 'POST', '/api/v1/transactions', csrfToken, {
    transaction_date: '2021-05-06',
    journal_entries: [
      {
        entry_date: '2021-05-06',
        postings: [
          { account_id: account.id, commodity_id: currencyID, quantity_value: '100', quantity_scale: 2 },
          { account_id: other.id, commodity_id: currencyID, quantity_value: '-100', quantity_scale: 2 }
        ]
      }
    ]
  });

  await page.goto('/app/ledger');
  await page.getByRole('button', { name: `Edit Kept ${suffix}`, exact: true }).click();
  const form = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Edit account' }) });
  await form.getByLabel('Name', { exact: true }).fill(`Renamed ${suffix}`);
  await form.getByRole('button', { name: 'Save account' }).click();
  await expect(form).toHaveCount(0);

  const stored = await apiExactText(page, 'GET', `/api/v1/accounts/${account.id}`);
  expect(JSON.parse(stored)).toMatchObject({
    name: `Renamed ${suffix}`, quantity_scale_override: 2, external_ref_hint: 'broker-7', cost_basis_method: 'average_cost'
  });
  expect(stored).toContain(`"metadata":${metadata}`);
});
