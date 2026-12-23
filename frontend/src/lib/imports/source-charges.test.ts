import { afterEach, describe, expect, it } from 'vitest';
import { amountPrivacy } from '#lib/money/privacy.svelte.ts';
import { onlySourceChargesChanged, sourceChargeViews } from './source-charges';

const charge = (name: string, amount: string, currency = 'GBP') => ({ name, amount, currency });

describe('sourceChargeViews', () => {
  afterEach(() => { amountPrivacy.hidden = false; });

  it('keeps the amount as sent, trailing zero and sign included, in the reader locale', () => {
    const row = { source_charges: [charge('STAMP_DUTY', '0.10'), charge('FINRA_FEE', '-1234.5', 'USD')] };
    expect(sourceChargeViews(row, 'en').map((view) => view.amount)).toEqual(['GBP 0.10', 'USD -1,234.5']);
    expect(sourceChargeViews(row, 'de').map((view) => view.amount)).toEqual(['GBP 0,10', 'USD -1.234,5']);
  });

  it('names every documented code and shows an unknown one as sent', () => {
    const codes = ['COMMISSION_TURNOVER', 'CURRENCY_CONVERSION_FEE', 'FINRA_FEE', 'FRENCH_TRANSACTION_TAX', 'PTM_LEVY',
      'STAMP_DUTY', 'STAMP_DUTY_RESERVE_TAX', 'TRANSACTION_FEE'];
    const names = sourceChargeViews({ source_charges: codes.map((code) => charge(code, '1')) }, 'en').map((view) => view.name);
    expect(new Set(names).size).toBe(codes.length);
    for (const name of names) expect(name).not.toContain('_');
    const unknown = ['SOME_NEW_LEVY', 'constructor'].map((code) => charge(code, '1'));
    expect(sourceChargeViews({ source_charges: unknown }, 'en').map((view) => view.name)).toEqual(['SOME_NEW_LEVY', 'constructor']);
  });

  it('hides every amount, readable or not, when amounts are hidden', () => {
    const row = { source_charges: [charge('STAMP_DUTY', '0.10'), charge('STAMP_DUTY', '1e-7')] };
    expect(sourceChargeViews(row, 'en')[1].amount).toBe('GBP 1e-7');
    amountPrivacy.hidden = true;
    expect(sourceChargeViews(row, 'en').map((view) => view.amount)).toEqual(['GBP ••••', 'GBP ••••']);
  });

  it('shows nothing for an unknown or an empty breakdown', () => {
    expect(sourceChargeViews({ source_charges: null }, 'en')).toEqual([]);
    expect(sourceChargeViews({ source_charges: [] }, 'en')).toEqual([]);
  });
});

describe('onlySourceChargesChanged', () => {
  it('leaves a changed trade to the ordinary source-change notice', () => {
    expect(onlySourceChargesChanged({ source_changed: false, source_charges_changed: true })).toBe(true);
    expect(onlySourceChargesChanged({ source_changed: true, source_charges_changed: true })).toBe(false);
    expect(onlySourceChargesChanged({ source_changed: false, source_charges_changed: false })).toBe(false);
  });
});
