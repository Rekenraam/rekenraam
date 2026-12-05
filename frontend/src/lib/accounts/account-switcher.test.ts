import { describe, expect, it } from 'vitest';
import { switchedRegisterHref } from './account-switcher.ts';

describe('account switcher destination ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  it('keeps the register lifecycle and date range for the chosen account', () => {
    const current = new URL('http://app.test/app/ledger/accounts/4/register?status=voided&after_date=2026-03-01&before_date=2026-03-31');
    expect(switchedRegisterHref(current, 9)).toBe('/app/ledger/accounts/9/register?status=voided&after_date=2026-03-01&before_date=2026-03-31');
  });

  it('drops what belongs to the account being left and invalid values', () => {
    const current = new URL('http://app.test/app/ledger/accounts/4/register?create=transaction&account_id=4&q=rent&after_date=2026-02-30&status=bogus');
    expect(switchedRegisterHref(current, 9)).toBe('/app/ledger/accounts/9/register');
  });
});
