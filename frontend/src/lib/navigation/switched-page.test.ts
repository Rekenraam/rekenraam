import { describe, expect, it } from 'vitest';
import { switchedCategoryHref, switchedInstrumentHref, switchedRegisterHref } from './switched-page.ts';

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

describe('category switcher destination ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  it('keeps the lifecycle, text search and date range for the chosen category', () => {
    const current = new URL('http://app.test/app/ledger/categories/4?status=posted&q=power&after_date=2026-03-01&before_date=2026-03-31');
    expect(switchedCategoryHref(current, 9)).toBe('/app/ledger/categories/9?status=posted&q=power&after_date=2026-03-01&before_date=2026-03-31');
  });

  it('drops what belongs to the category being left and invalid values', () => {
    const current = new URL('http://app.test/app/ledger/categories/4?create=transaction&category_id=4&needs_review=true&before_date=2026-13-01&status=bogus');
    expect(switchedCategoryHref(current, 9)).toBe('/app/ledger/categories/9');
  });
});

describe('instrument switcher destination ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  it('keeps the lifecycle, text search and date range for the chosen instrument', () => {
    const current = new URL('http://app.test/app/investments/instruments/4?status=posted&q=dividend&after_date=2026-03-01&before_date=2026-03-31');
    expect(switchedInstrumentHref(current, 9)).toBe('/app/investments/instruments/9?status=posted&q=dividend&after_date=2026-03-01&before_date=2026-03-31');
  });

  it('drops what belongs to the instrument being left and invalid values', () => {
    const current = new URL('http://app.test/app/investments/instruments/4?create=transaction&commodity_id=4&after_date=2026-02-30&status=bogus');
    expect(switchedInstrumentHref(current, 9)).toBe('/app/investments/instruments/9');
  });
});
