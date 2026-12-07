import { describe, expect, it } from 'vitest';
import {
  dividendDefaultMarks,
  dropStaleDividendDefaults,
  emptyDividendDefaultFields,
  fillFromDividendDefault,
  ownerChoseIncomeAccount,
  ownerChoseWithholdingAccount,
  ownerToggledWithholding,
  ownerTypedWithholdingAmount,
  restoreDividendDefaultFields,
  staleDividendDefaults,
  takeBackDividendDefaults,
  type DividendDefaultFields
} from './dividend-default-form.ts';

const income = [{ id: 1, status: 'active' }, { id: 2, status: 'active' }];
const withholding = [{ id: 7, status: 'active' }, { id: 8, status: 'active' }];
const today = [...income, ...withholding];
const accounts = { income, withholding, today };
const fullDefault = { income_account_id: 1, withholding_account_id: 7, default_withholding_value: '125', default_withholding_scale: 2 };

const filled = (fields: Partial<DividendDefaultFields> = {}) =>
  fillFromDividendDefault({ ...emptyDividendDefaultFields(), ...fields }, fullDefault, accounts, 'en');

describe('dividend default form state (#664 review, #88)', () => {
  describe('what a default fills', () => {
    it('fills both accounts and the fixed amount, marks them and switches withholding on', () => {
      expect(filled()).toEqual({
        incomeAccountID: '1', withholdingAccountID: '7', withholdingStr: '1.25', showWithholding: true,
        incomeFromDefault: true, withholdingFromDefault: true, withholdingAmountFromDefault: true,
        withholdingShownByDefault: true, withholdingVisibilityChosen: false
      });
    });

    it('formats the amount for the locale', () => {
      expect(fillFromDividendDefault(emptyDividendDefaultFields(), fullDefault, accounts, 'nl').withholdingStr).toBe('1,25');
    });

    it('leaves what the owner chose or typed', () => {
      const next = filled({ incomeAccountID: '2', withholdingAccountID: '8', withholdingStr: '5.00', showWithholding: true });
      expect(next).toMatchObject({ incomeAccountID: '2', withholdingAccountID: '8', withholdingStr: '5.00',
        incomeFromDefault: false, withholdingFromDefault: false, withholdingAmountFromDefault: false, withholdingShownByDefault: false });
    });

    it('fills no amount from a default without one, nor a rate', () => {
      const next = fillFromDividendDefault(emptyDividendDefaultFields(), { income_account_id: 1, withholding_account_id: null, default_withholding_value: null }, accounts);
      expect(next).toMatchObject({ incomeAccountID: '1', withholdingAccountID: '', withholdingStr: '', showWithholding: false, withholdingAmountFromDefault: false });
    });

    it('does not fill an account archived today or not offered on the date', () => {
      const next = fillFromDividendDefault(emptyDividendDefaultFields(), { income_account_id: 1, withholding_account_id: 9 }, { ...accounts, today: [{ id: 1, status: 'archived' }] });
      expect(next).toMatchObject({ incomeAccountID: '', incomeFromDefault: false, withholdingAccountID: '', withholdingFromDefault: false });
    });

    it('fills the amount but leaves the switch once the owner toggled it', () => {
      const next = filled({ withholdingVisibilityChosen: true });
      expect(next).toMatchObject({ withholdingStr: '1.25', withholdingAmountFromDefault: true, showWithholding: false, withholdingShownByDefault: false });
    });
  });

  describe('what an instrument or date change, or a refusal, takes back', () => {
    it('takes back everything the default filled, so the next default applies', () => {
      const back = takeBackDividendDefaults(filled());
      expect(back).toEqual(emptyDividendDefaultFields());
      expect(fillFromDividendDefault(back, { ...fullDefault, income_account_id: 2, withholding_account_id: 8, default_withholding_value: '275' }, accounts, 'en'))
        .toMatchObject({ incomeAccountID: '2', withholdingAccountID: '8', withholdingStr: '2.75', withholdingAmountFromDefault: true });
    });

    it('keeps the owner\'s choices and their toggle', () => {
      let fields = filled({ withholdingVisibilityChosen: true, showWithholding: true });
      fields = ownerChoseIncomeAccount({ ...fields, incomeAccountID: '2' });
      fields = ownerTypedWithholdingAmount({ ...fields, withholdingStr: '5.00' });
      expect(takeBackDividendDefaults(fields)).toMatchObject({
        incomeAccountID: '2', withholdingAccountID: '', withholdingStr: '5.00', showWithholding: true, withholdingVisibilityChosen: true
      });
    });
  });

  describe('what the owner\'s edits keep', () => {
    it('a chosen account is no longer the default\'s', () => {
      expect(ownerChoseIncomeAccount(filled()).incomeFromDefault).toBe(false);
      expect(ownerChoseWithholdingAccount(filled()).withholdingFromDefault).toBe(false);
    });

    it('a typed amount is the owner\'s, and so is the switch that shows it', () => {
      const typed = ownerTypedWithholdingAmount(filled());
      expect(typed).toMatchObject({ withholdingAmountFromDefault: false, withholdingShownByDefault: false, showWithholding: true });
    });

    it('a toggle keeps the amount automatic but makes the switch the owner\'s', () => {
      const toggled = ownerToggledWithholding(filled());
      expect(toggled).toMatchObject({ withholdingAmountFromDefault: true, withholdingShownByDefault: false, withholdingVisibilityChosen: true });
    });
  });

  describe('a default that stops applying today', () => {
    it('is stale until today\'s list has loaded, then only while archived or missing there', () => {
      expect(staleDividendDefaults(filled(), undefined)).toEqual({ income: true, withholding: true });
      expect(staleDividendDefaults(filled(), today)).toEqual({ income: false, withholding: false });
      expect(staleDividendDefaults(filled(), [{ id: 1, status: 'archived' }, { id: 7, status: 'active' }])).toEqual({ income: true, withholding: false });
    });

    it('an owner\'s choice is never stale', () => {
      expect(staleDividendDefaults(ownerChoseIncomeAccount(filled()), [])).toMatchObject({ income: false });
    });

    it('takes back only the stale accounts, and nothing before today\'s list loads', () => {
      const fields = filled();
      expect(dropStaleDividendDefaults(fields, undefined)).toBe(fields);
      expect(dropStaleDividendDefaults(fields, [{ id: 7, status: 'active' }])).toMatchObject({
        incomeAccountID: '', incomeFromDefault: false, withholdingAccountID: '7', withholdingFromDefault: true, withholdingStr: '1.25'
      });
    });
  });

  describe('the marks a request carries', () => {
    const all = { income_account_id: 4, withholding_account_id: 7, withholding_value: '125' };

    it('marks each value the default filled and the request sends', () => {
      expect(dividendDefaultMarks(filled(), all)).toEqual({
        income_account_from_default: true, withholding_account_from_default: true, withholding_amount_from_default: true
      });
    });

    it('never marks a typed amount or a chosen account', () => {
      let fields = ownerTypedWithholdingAmount(filled());
      fields = ownerChoseIncomeAccount(fields);
      expect(dividendDefaultMarks(fields, all)).toEqual({ withholding_account_from_default: true });
    });

    it('sends no mark for a value the request leaves out', () => {
      expect(dividendDefaultMarks(filled(), { income_account_id: 4 })).toEqual({ income_account_from_default: true });
    });

    // PR #137 review: the parser reports switched-off withholding as null, and
    // a mark sent without its amount is a 400 that blocked the save.
    it('sends no withholding mark once the owner switches withholding off', () => {
      const fields = ownerToggledWithholding(filled());
      expect(dividendDefaultMarks(fields, { income_account_id: 4, withholding_account_id: undefined, withholding_value: null })).toEqual({
        income_account_from_default: true
      });
    });
  });

  it('restores a working copy\'s fields and ignores what it does not hold', () => {
    const restored = restoreDividendDefaultFields(emptyDividendDefaultFields(), { withholdingStr: '1.25', withholdingAmountFromDefault: true, showWithholding: 'yes' });
    expect(restored).toMatchObject({ withholdingStr: '1.25', withholdingAmountFromDefault: true, showWithholding: false });
  });
});
