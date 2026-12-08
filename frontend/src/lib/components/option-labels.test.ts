import { describe, expect, it } from 'vitest';
import type { AccountResponse } from '#lib/api/accounts.ts';
import type { CategoryResponse } from '#lib/api/categories.ts';
import { accountOptionLabel, accountOptionLabelByID, accountsAmong, accountStatusLabel, institutionOptionLabel, positionOptionLabels } from '#lib/accounts/account-labels.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import { categoryOptionLabel, categoryStatusLabel, categoryTypeLabel } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';
import { apartFrom, distinctOptionLabels, optionLabelIn, optionReading, type OptionIdentity } from './option-labels.ts';
import { instrumentOptionLabel, instrumentOptionLabelByID, instrumentsAmong, instrumentTickerOptionLabel, pickedInstrumentLabels, type InstrumentOptionSource, type TickerFormat } from '#lib/investments/instrument-labels.ts';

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

const instrument = (commodity_id: number, display_name: string, symbol?: string, extra: Partial<InstrumentOptionSource> = {}): InstrumentOptionSource => ({
  commodity_id, display_name, symbol, commodity_code: `${symbol ?? 'INS'}.${commodity_id}`, ...extra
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
    const instruments = [instrument(10, 'Equity', 'EQ'), instrument(11, 'US · Equity', 'USEQ'), instrument(12, 'Bonds', 'BND')];
    const labels = positionOptionLabels(holdings, accounts, holding => holding.account_id,
      instruments, holding => instruments.find(item => item.display_name === holding.instrument)!.commodity_id);
    expect(holdings.map(holding => labels.get(holding))).toEqual([
      `Brokerage · US · Equity (${number(1)})`, `Brokerage · US · Equity (${number(2)})`, 'Pension · Equity', 'Pension · Bonds'
    ]);
  });

  it('tells holdings of same-named instruments in one account apart', () => {
    const accounts = [account(1, 'Brokerage')];
    const instruments = [
      instrument(10, 'Global Equity', 'VWRL', { exchange_code: 'AEB' }), instrument(11, 'Global Equity', 'VWRL', { exchange_code: 'LSE' }),
      instrument(12, 'Bonds', 'BND'), instrument(13, 'Global Equity', 'VWCE')
    ];
    const holdings = [{ commodity_id: 10, currency: 'EUR' }, { commodity_id: 11, currency: 'GBP' }, { commodity_id: 12, currency: 'USD' }];
    const labels = positionOptionLabels(holdings, accounts, () => 1, instruments, holding => holding.commodity_id, holding => [holding.currency]);
    // Labelled among the instruments the holdings offer: VWCE is held nowhere, so it changes nothing.
    expect(holdings.map(holding => labels.get(holding))).toEqual([
      'Brokerage · Global Equity (AEB · VWRL.10) · EUR', 'Brokerage · Global Equity (LSE · VWRL.11) · GBP', 'Brokerage · Bonds · USD'
    ]);
    const unknown = { commodity_id: 99 };
    expect(positionOptionLabels([unknown], accounts, () => 1, instruments, holding => holding.commodity_id).get(unknown))
      .toBe(`Brokerage · ${number(99)}`);
  });

  it('answers each option of a labelled list without building identities again', () => {
    const list = Array.from({ length: 10 }, (_, index) => ({ id: index + 1, name: index % 2 ? 'Savings' : 'Checking' }));
    let built = 0;
    const identify = () => {
      built++;
      return (item: { id: number; name: string }): OptionIdentity => ({ id: item.id, title: item.name });
    };
    const cache = new WeakMap<readonly { id: number; name: string }[], Map<number, string>>();
    const shown = list.map(item => optionLabelIn(cache, identify, item, list, item => item.id));
    expect(shown[0]).toBe(`Checking (${number(1)})`);
    expect(built).toBe(1);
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

// Instrument display names need not be unique: two share classes or two
// listings of one fund (#129).
describe('instrument option labels', () => {
  it('keeps the plain name of an instrument no other option shares', () => {
    const list = [instrument(1, 'Global Equity', 'VWRL'), instrument(2, 'Bonds', 'BND')];
    expect(list.map(item => instrumentOptionLabel(item, list))).toEqual(['Global Equity', 'Bonds']);
  });

  it('tells same-named instruments apart by symbol, exchange, ISIN and code', () => {
    const list = [
      instrument(1, 'Global Equity', 'VWRL', { commodity_code: 'VWRL', exchange_code: 'AEB' }),
      instrument(2, 'Global Equity', 'VWCE', { commodity_code: 'VWCE', exchange_code: 'AEB' }),
      instrument(3, 'Global  equity ', 'VWRL', { commodity_code: 'VWRL.L', exchange_code: 'LSE', identifiers: { isin: 'IE00B3RBWM25' } })
    ];
    expect(list.map(item => instrumentOptionLabel(item, list))).toEqual([
      'Global Equity (VWRL · AEB)', 'Global Equity (VWCE · AEB)', 'Global  equity (VWRL · LSE · IE00B3RBWM25 · VWRL.L)'
    ]);
  });

  it('numbers same-named instruments nothing else tells apart, and names an unnamed one by its code', () => {
    // A code that repeats the name is no detail: Fund and FUND read alike.
    const list = [
      instrument(4, 'Fund', undefined, { commodity_code: 'Fund' }), instrument(5, 'Fund', 'fund', { commodity_code: 'FUND' }),
      instrument(6, 'Fund'), instrument(7, '', 'X', { commodity_code: 'XCODE' })
    ];
    expect(list.map(item => instrumentOptionLabel(item, list))).toEqual([`Fund (${number(4)})`, `Fund (${number(5)})`, 'Fund (INS.6)', 'XCODE']);
  });

  it('labels a holding\'s instrument among the instruments held, by commodity ID', () => {
    const catalog = [instrument(1, 'Global Equity', 'VWRL'), instrument(2, 'Global Equity', 'VWCE'), instrument(3, 'Bonds', 'BND')];
    const held = instrumentsAmong(catalog, [1, 3, 1]);
    expect(held.map(item => item.commodity_id)).toEqual([1, 3]);
    expect(instrumentOptionLabelByID(catalog, 1, held)).toBe('Global Equity');
    expect(instrumentOptionLabelByID(catalog, 1, catalog)).toBe('Global Equity (VWRL · VWRL.1)');
    expect(instrumentOptionLabelByID(catalog, 42, held)).toBe(number(42));
  });

  it('names an action\'s old and new instrument as their pickers did, and apart from each other', () => {
    const catalog = [
      instrument(1, 'Old Co', 'OLD'), instrument(2, 'Global Equity', 'VWRL'), instrument(3, 'Global Equity', 'VWCE'),
      instrument(4, 'Bonds', 'BND')
    ];
    const picked = (old: [number, number[]], next: [number, number[]]) => [...pickedInstrumentLabels(catalog, [
      { commodityID: old[0], shown: old[1] }, { commodityID: next[0], shown: next[1] }
    ]).values()];
    // A differently named source keeps the successor's ticker its picker showed.
    expect(picked([1, [1]], [3, [2, 3, 4]])).toEqual(['Old Co', 'Global Equity (VWCE · VWCE.3)']);
    // Each unique in its own picker, the two namesakes still differ in the preview.
    expect(picked([2, [2]], [3, [3, 4]])).toEqual(['Global Equity (VWRL · VWRL.2)', 'Global Equity (VWCE · VWCE.3)']);
    expect(picked([1, [1]], [4, [4]])).toEqual(['Old Co', 'Bonds']);
    expect(picked([1, [1]], [0, [4]])).toEqual(['Old Co']);
  });

  it('keeps the number a picker gave, though the source reads like another option', () => {
    // The picker numbers listing 11 because option 12 is named *Fund (X)*.
    // The source, also named *Fund (X)*, must not change what 11 is called.
    const funds = [
      instrument(10, 'Fund', 'Y', { commodity_code: 'Y' }), instrument(11, 'Fund', 'X', { commodity_code: 'X' }),
      instrument(12, 'Fund (X)', 'Z', { commodity_code: 'Z' }), instrument(13, 'Fund (X)', 'W', { commodity_code: 'W' })
    ];
    const offered = funds.slice(0, 3);
    expect(instrumentOptionLabel(funds[1], offered)).toBe(`Fund (X · ${number(11)})`);
    expect([...pickedInstrumentLabels(funds, [{ commodityID: 13, shown: [13] }, { commodityID: 11, shown: [10, 11, 12] }]).values()])
      .toEqual(['Fund (X)', `Fund (X · ${number(11)})`]);
    // A ticker inside a word of the name (EQ and IT both occur in Equity)
    // was never shown, so it still tells the picks apart.
    const equities = [instrument(11, 'Global Equity', 'EQ', { commodity_code: 'EQ' }), instrument(12, 'Global Equity', 'IT', { commodity_code: 'IT' })];
    expect([...pickedInstrumentLabels(equities, [{ commodityID: 11, shown: [11] }, { commodityID: 12, shown: [12] }]).values()])
      .toEqual(['Global Equity (EQ)', 'Global Equity (IT)']);
    // Picked labels that read alike gain only what the label does not already show.
    expect([...pickedInstrumentLabels(funds, [{ commodityID: 13, shown: [13] }, { commodityID: 12, shown: [12] }]).values()])
      .toEqual(['Fund (X) (W)', 'Fund (X) (Z)']);
  });

  it('tells an instrument its list does not hold apart from the list\'s options', () => {
    const list = [instrument(1, 'Global Equity', 'VWRL', { commodity_code: 'VWRL' })];
    expect(instrumentOptionLabel(instrument(2, 'Global Equity', 'VWRL', { commodity_code: 'VWRL' }), list)).toBe(`Global Equity (${number(2)})`);
  });
});

describe('instrument options that always show their ticker', () => {
  const tickerLabels = (list: InstrumentOptionSource[], format: TickerFormat) =>
    list.map(item => instrumentTickerOptionLabel(item, list, format));

  it('keeps each select\'s own label, ticker included, for an instrument no other option resembles', () => {
    const list = [
      instrument(1, 'Global Equity', 'VWRL'), instrument(2, 'Bonds', undefined, { commodity_code: 'BND' }),
      instrument(3, 'VWCE', 'VWCE'), instrument(4, 'Unassigned', 'UNASSIGNED')
    ];
    // Each select's label as it was before #140, a name that repeats the ticker included.
    expect(tickerLabels(list, 'ticker-first')).toEqual(['VWRL · Global Equity', 'BND · Bonds', 'VWCE · VWCE', 'UNASSIGNED · Unassigned']);
    expect(tickerLabels(list, 'name-first')).toEqual(['Global Equity (VWRL)', 'Bonds (BND)', 'VWCE (VWCE)', 'Unassigned (UNASSIGNED)']);
    expect(tickerLabels(list, 'ticker-first-other-name')).toEqual(['VWRL · Global Equity', 'BND · Bonds', 'VWCE', 'UNASSIGNED · Unassigned']);
    // So an instrument named like a select's own blank choice never reads as it.
    expect(tickerLabels(list, 'name-first').map(optionReading)).not.toContain(optionReading(m.income_coverage_payer_unassigned()));
  });

  it('tells two listings of one fund apart by exchange and code, never by what they share', () => {
    const isin = { isin: 'IE00B3RBWM25' };
    const listed = [
      instrument(1, 'Global Equity', 'VWRL', { commodity_code: 'VWRL.AS', exchange_code: 'XAMS', identifiers: isin }),
      instrument(2, 'Global Equity', 'VWRL', { commodity_code: 'VWRL.L', exchange_code: 'XLON', identifiers: isin }),
      instrument(3, 'Bonds', 'BND')
    ];
    expect(tickerLabels(listed, 'ticker-first')).toEqual(['VWRL · Global Equity (XAMS · VWRL.AS)', 'VWRL · Global Equity (XLON · VWRL.L)', 'BND · Bonds']);
    expect(tickerLabels(listed, 'name-first')).toEqual(['Global Equity (VWRL) (XAMS · VWRL.AS)', 'Global Equity (VWRL) (XLON · VWRL.L)', 'Bonds (BND)']);
    // The reproduction of #140: no exchange, so the codes tell them apart.
    const coded = [
      instrument(1, 'Global Equity', 'VWRL', { commodity_code: 'VWRL.AS' }), instrument(2, 'Global Equity', 'VWRL', { commodity_code: 'VWRL.L' })
    ];
    expect(tickerLabels(coded, 'ticker-first')).toEqual(['VWRL · Global Equity (VWRL.AS)', 'VWRL · Global Equity (VWRL.L)']);
    expect(new Set(tickerLabels(coded, 'name-first').map(optionReading)).size).toBe(2);
  });

  it('names the exchange by its MIC when the listing has no exchange code', () => {
    const listed = [
      instrument(1, 'Global Equity', 'VWRL', { commodity_code: 'FUND1', mic: 'XAMS' }),
      instrument(2, 'Global Equity', 'VWRL', { commodity_code: 'FUND2', mic: 'XLON' })
    ];
    expect(tickerLabels(listed, 'ticker-first')).toEqual(['VWRL · Global Equity (XAMS · FUND1)', 'VWRL · Global Equity (XLON · FUND2)']);
    expect(listed.map(item => instrumentOptionLabel(item, listed))).toEqual(['Global Equity (XAMS · FUND1)', 'Global Equity (XLON · FUND2)']);
    // An exchange code, where there is one, is the exchange shown.
    const both = listed.map((item, index) => ({ ...item, exchange_code: ['AEB', 'LSE'][index] }));
    expect(tickerLabels(both, 'name-first')).toEqual(['Global Equity (VWRL) (AEB · FUND1)', 'Global Equity (VWRL) (LSE · FUND2)']);
  });

  it('numbers listings whose details read the same, and a held value apart from the list', () => {
    // A code that repeats the shown ticker tells nothing apart.
    const list = [instrument(1, 'Fund', 'X', { commodity_code: 'X' }), instrument(2, 'Fund', 'X', { commodity_code: 'x' })];
    expect(tickerLabels(list, 'ticker-first')).toEqual([`X · Fund (${number(1)})`, `X · Fund (${number(2)})`]);
    const offered = [instrument(1, 'Fund', 'X', { commodity_code: 'X' })];
    expect(instrumentTickerOptionLabel(instrument(2, 'Fund', 'X', { commodity_code: 'x' }), offered, 'name-first')).toBe(`Fund (X) (${number(2)})`);
  });
});
