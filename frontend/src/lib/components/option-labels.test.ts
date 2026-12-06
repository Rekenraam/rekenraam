import { describe, expect, it } from 'vitest';
import type { AccountResponse } from '#lib/api/accounts.ts';
import type { CategoryResponse } from '#lib/api/categories.ts';
import { accountOptionLabel, accountOptionLabelByID, accountsAmong, accountStatusLabel, institutionOptionLabel, positionOptionLabels } from '#lib/accounts/account-labels.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import { categoryOptionLabel, categoryStatusLabel, categoryTypeLabel } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';
import { apartFrom, distinctOptionLabels, optionReading } from './option-labels.ts';

const number = (id: number) => m.search_object_number({ id });
const labels = (options: Parameters<typeof distinctOptionLabels>[0]) => [...distinctOptionLabels(options).values()];

// Bug class 97: an option's visible text, which is also its accessible name,
// identifies one object.
describe('distinct option labels', () => {
  it('keeps a plain title that reads like no other option', () => {
    expect(labels([{ id: 1, title: 'Rent', details: ['Housing'] }, { id: 2, title: 'Water', details: ['Utilities'] }]))
      .toEqual(['Rent', 'Water']);
  });

  it('shows details only for options that read the same', () => {
    expect(labels([
      { id: 1, title: 'Fees', details: ['Bank', undefined, ' '] }, { id: 2, title: 'Fees', details: ['Investments'] },
      { id: 3, title: 'Rent', details: ['Housing'] }
    ])).toEqual(['Fees (Bank)', 'Fees (Investments)', 'Rent']);
  });

  it('shows no detail every namesake shares', () => {
    expect(labels([
      { id: 1, title: 'Fees', details: ['Expense', 'Bank'] }, { id: 2, title: 'Fees', details: ['expense', 'Investments'] }
    ])).toEqual(['Fees (Bank)', 'Fees (Investments)']);
  });

  it('numbers options their details do not tell apart, and only those', () => {
    expect(labels([
      { id: 7, title: 'Savings' }, { id: 8, title: 'Savings' }, { id: 9, title: 'Savings', details: ['SAV2'] }
    ])).toEqual([`Savings (${number(7)})`, `Savings (${number(8)})`, 'Savings (SAV2)']);
  });

  it('compares the whole option as it is read: spacing, case, accents and invisible characters set aside', () => {
    expect(labels([
      { id: 1, title: 'Home insurance' }, { id: 2, title: 'home  insurance' }, { id: 3, title: 'Café' },
      { id: 4, title: 'cafe​' }, { id: 5, title: 'Water' }
    ])).toEqual([`Home insurance (${number(1)})`, `home  insurance (${number(2)})`, `Café (${number(3)})`,
      `cafe​ (${number(4)})`, 'Water']);
  });

  it('numbers the options whose details made them read like another option', () => {
    expect(labels([{ id: 1, title: 'Fees', details: ['Bank'] }, { id: 2, title: 'Fees' }, { id: 3, title: 'Fees (Bank)' }]))
      .toEqual([`Fees (Bank · ${number(1)})`, 'Fees', `Fees (Bank) (${number(3)})`]);
  });
});

const account = (id: number, name: string, extra: Partial<AccountResponse> = {}): AccountResponse => ({
  id, book_id: 1, is_system: false, status: 'active', name, code: '', account_class: 'asset', account_kind: 'checking',
  allows_postings: true, has_activity: false, comment_markdown: '', metadata: {}, ...extra
} as AccountResponse);

describe('account option labels', () => {
  it('tells same-named accounts apart by parent, code and status, then by number', () => {
    const list = [
      account(1, 'Broker A'), account(2, 'Broker B'),
      account(3, 'Cash', { parent_account_id: 1 }), account(4, 'Cash', { parent_account_id: 2 }),
      account(5, 'Savings', { code: 'SAV-ING' }), account(6, 'Savings', { status: 'closed' }),
      account(7, 'Wallet'), account(8, 'Wallet'), account(9, 'Rent')
    ];
    expect(list.map(item => accountOptionLabel(item, list))).toEqual([
      'Broker A', 'Broker B', 'Cash (Broker A)', 'Cash (Broker B)', 'Savings (SAV-ING)',
      `Savings (${accountStatusLabel('closed')})`, `Wallet (${number(7)})`, `Wallet (${number(8)})`, 'Rent'
    ]);
  });

  it('tells a current value its list does not offer apart from that list', () => {
    const list = [account(1, 'Savings'), account(2, 'Checking')];
    expect(accountOptionLabel(account(3, 'Savings', { status: 'closed' }), list)).toBe(`Savings (${accountStatusLabel('closed')})`);
    expect(accountOptionLabel(list[1], list)).toBe('Checking');
  });

  it('never labels an unavailable value like an option its select shows', () => {
    const list = [account(1, 'Cash', { code: 'BROKER' }), account(2, 'Savings')];
    const unavailable = account(3, 'Cash');
    const shown = [accountOptionLabel(unavailable, list), ...list.map(item => accountOptionLabel(item, list))];
    expect(shown).toEqual([`Cash (${number(3)})`, 'Cash', 'Savings']);
    expect(accountOptionLabel(account(4, 'Cash', { code: 'OLD' }), list)).toBe('Cash (OLD)');
  });

  it('keeps a held value apart even from an option named like its numbered label', () => {
    const list = [account(1, 'Cash'), account(2, `Cash (${number(3)})`)];
    const held = accountOptionLabel(account(3, 'Cash'), list);
    const shown = list.map(item => accountOptionLabel(item, list));
    expect(shown).toEqual(['Cash', `Cash (${number(3)})`]);
    expect(shown.map(optionReading)).not.toContain(optionReading(held));
  });

  it('tells holdings in same-named accounts apart among the positions offered', () => {
    const accounts = [account(1, 'Shares'), account(2, 'Shares'), account(3, 'Shares'), account(4, 'Pension')];
    const positions = [{ account_id: 1 }, { account_id: 2 }, { account_id: 4 }, { account_id: 4 }];
    const held = accountsAmong(accounts, positions.map(position => position.account_id));
    expect(held.map(item => item.id)).toEqual([1, 2, 4]);
    expect(positions.map(position => accountOptionLabelByID(accounts, position.account_id, held)))
      .toEqual([`Shares (${number(1)})`, `Shares (${number(2)})`, 'Pension', 'Pension']);
  });

  it('tells holdings apart by their whole label, not only the account part', () => {
    const accounts = [account(1, 'Brokerage · US'), account(2, 'Brokerage'), account(3, 'Pension')];
    const holdings = [
      { account_id: 1, instrument: 'Equity' }, { account_id: 2, instrument: 'US · Equity' },
      { account_id: 3, instrument: 'Equity' }, { account_id: 3, instrument: 'Bonds' }
    ];
    const labels = positionOptionLabels(holdings, accounts, holding => holding.account_id, holding => [holding.instrument]);
    expect(holdings.map(holding => labels.get(holding))).toEqual([
      `Brokerage · US · Equity (${number(1)})`, `Brokerage · US · Equity (${number(2)})`, 'Pension · Equity', 'Pension · Bonds'
    ]);
  });

  it('numbers a fixed label until it reads like none shown beside it', () => {
    expect(apartFrom('Savings (archived)', 3, ['Checking'])).toBe('Savings (archived)');
    expect(apartFrom('Savings (archived)', 3, ['Savings (Archived)', `Savings (archived) (${number(3)})`]))
      .toBe(`Savings (archived) (${number(3)}) (${number(3)})`);
  });

  it('tells a system account apart by the role name it shows', () => {
    const clearing = account(1, 'transfer_clearing', { code: 'transfer_clearing', system_role: 'transfer_clearing' });
    const cash = account(2, m.account_system_role_transfer_clearing());
    const list = [clearing, cash];
    const transfer = m.account_system_role_transfer_clearing();
    expect(list.map(item => accountOptionLabel(item, list))).toEqual([`${transfer} (${number(1)})`, `${transfer} (${number(2)})`]);
    expect(accountOptionLabel(clearing, [clearing])).toBe(m.account_system_role_transfer_clearing());
  });

  it('names the bank of same-named accounts where the picker has institutions', () => {
    const institutions = [{ id: 10, name: 'North Bank' }, { id: 11, name: 'South Bank' }];
    const list = [account(1, 'Checking', { institution_id: 10 }), account(2, 'Checking', { institution_id: 11 })];
    expect(list.map(item => accountOptionLabel(item, list, undefined, institutions))).toEqual(['Checking (North Bank)', 'Checking (South Bank)']);
  });

  it('names the unnamed starter cash account as Ledger does', () => {
    const starter = account(4, '', { code: 'cash:USD', metadata: { starter_key: 'cash', currency_code: 'USD' } });
    expect(accountOptionLabel(starter, [starter])).toBe(m.accounts_starter_cash_name({ currency: 'USD' }));
  });

  it('never tells the starter cash account apart by the code the server gave it', () => {
    const cash = m.accounts_starter_cash_name({ currency: 'USD' });
    const starter = account(4, '', { code: 'cash:USD', metadata: { starter_key: 'cash', currency_code: 'USD' } });
    const owners = account(5, cash);
    const list = [starter, owners];
    expect(list.map(item => accountOptionLabel(item, list))).toEqual([`${cash} (${number(4)})`, `${cash} (${number(5)})`]);
    const recoded = account(4, '', { code: 'wallet', metadata: { starter_key: 'cash', currency_code: 'USD' } });
    expect(accountOptionLabel(recoded, [recoded, owners])).toBe(`${cash} (wallet)`);
  });
});

const category = (id: number, name: string, extra: Partial<CategoryResponse> = {}): CategoryResponse => ({
  id, book_id: 1, status: 'active', name, code: '', category_type: 'expense', allows_postings: true,
  is_builtin: false, is_starter: false, metadata: {}, ...extra
} as CategoryResponse);

describe('category option labels', () => {
  it('tells same-named children of two parents apart by their path', () => {
    const list = [
      category(1, 'Bank'), category(2, 'Investments'), category(3, 'Fees', { parent_category_id: 1 }),
      category(4, 'Fees', { parent_category_id: 2 }), category(5, 'Groceries')
    ];
    expect(list.map(item => categoryOptionLabel(item, list))).toEqual([
      'Bank', 'Investments', 'Fees (Bank)', 'Fees (Investments)', 'Groceries'
    ]);
  });

  it('tells an income and an expense namesake apart, and an archived one by status', () => {
    const list = [category(1, 'Refunds'), category(2, 'Refunds', { category_type: 'income' }),
      category(3, 'Gifts'), category(4, 'Gifts', { status: 'archived' })];
    const expense = categoryTypeLabel('expense');
    expect(list.map(item => categoryOptionLabel(item, list))).toEqual([
      `Refunds (${expense})`, `Refunds (${categoryTypeLabel('income')})`,
      'Gifts', `Gifts (${categoryStatusLabel('archived')})`
    ]);
  });
});

describe('institution option labels', () => {
  const institution = (id: number, name: string, extra: Partial<InstitutionResponse> = {}) =>
    ({ id, book_id: 1, status: 'active', name, kind: 'bank', comment_markdown: '', address: {}, metadata: {}, ...extra }) as InstitutionResponse;

  it('tells same-named institutions apart by country, then by number', () => {
    const list = [institution(1, 'ING', { country_code: 'NL' }), institution(2, 'ING', { country_code: 'BE' }),
      institution(3, 'Revolut'), institution(4, 'Revolut'), institution(5, 'Bunq')];
    expect(list.map(item => institutionOptionLabel(item, list))).toEqual([
      'ING (NL)', 'ING (BE)', `Revolut (${number(3)})`, `Revolut (${number(4)})`, 'Bunq'
    ]);
  });
});
