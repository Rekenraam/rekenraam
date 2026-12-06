import { describe, expect, it } from 'vitest';
import type { SearchCatalogItem } from '#lib/api/search.ts';
import { builtinCategoryLabel } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';
import { searchItems } from './search-items.ts';
import { createSearchIndex, normalizeSearch, searchResults, searchSections, sectionOrder, shownResults } from './search-model.ts';

const base: SearchCatalogItem = { kind: 'account', id: 9, name: '', code: 'cash:USD', builtin_key: '', starter_key: 'cash', currency_code: 'USD',
  status: 'active', account_kind: 'cash', institution_id: null, institution_name: null, institution_country_code: null, parent_category_id: null, held: false };

function title(item: SearchCatalogItem): string | undefined {
  return searchItems([item], false).find((result) => result.id === `${item.kind}:${item.id}`)?.title;
}

describe('search catalog titles', () => {
  it('never details the starter cash account by the code the server gave it, but still finds it by that code', () => {
    const result = searchItems([base], false).find(item => item.id === 'account:9');
    expect(result?.detail).toBeUndefined();
    expect(result?.keywords).toContain('cash:USD');
  });

  it('titles the unnamed starter cash account as Ledger does (#597 sweep)', () => {
    expect(title(base)).toBe(m.accounts_starter_cash_name({ currency: 'USD' }));
  });

  it('keeps account names and codes, category keys and instrument names', () => {
    expect(title({ ...base, name: 'Wallet' })).toBe('Wallet');
    expect(title({ ...base, starter_key: null, currency_code: null, code: 'CHK' })).toBe('CHK');
    expect(title({ ...base, kind: 'category', id: 3, code: 'expense_food_groceries', builtin_key: 'expense.food.groceries', starter_key: null, currency_code: null }))
      .toBe(builtinCategoryLabel('expense.food.groceries'));
    expect(title({ ...base, kind: 'instrument', id: 5, name: 'Acme', code: 'ACME USD', starter_key: null, currency_code: null })).toBe('Acme');
  });
});

describe('account switcher sections ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  const account = (id: number, name: string, institution?: [number, string, string | null]): SearchCatalogItem => ({
    ...base, id, name, code: '', starter_key: null, currency_code: null,
    institution_id: institution?.[0] ?? null, institution_name: institution?.[1] ?? null, institution_country_code: institution?.[2] ?? null
  });
  const catalog: SearchCatalogItem[] = [
    account(1, 'Everyday', [20, 'Zeta Bank', 'DE']),
    account(2, 'Wallet'),
    account(3, 'Joint', [10, 'Alpha Bank', 'NL']),
    account(4, 'Savings', [10, 'Alpha Bank', 'NL']),
    account(5, 'Card', [30, 'Country-free', null]),
    { ...account(6, 'Old', [10, 'Alpha Bank', 'NL']), status: 'closed' as const },
    { ...base, kind: 'payee', id: 7, name: 'Alpha Bank fees', starter_key: null, currency_code: null }
  ];
  const items = searchItems(catalog, false, 'en');
  const index = createSearchIndex(items);
  const scoped = (query: string, inactive = false) =>
    searchSections(sectionOrder(searchResults(items, index, query, 'account', inactive, 'en'), 'en'))
      .map(part => [part.section.label, part.section.detail, part.items.map(item => item.objectId)]);

  it('groups accounts by institution and country, no institution last', () => {
    expect(scoped('')).toEqual([
      ['Alpha Bank', 'Netherlands', [3, 4]],
      ['Country-free', undefined, [5]],
      ['Zeta Bank', 'Germany', [1]],
      [m.accounts_group_no_institution(), undefined, [2]]
    ]);
  });

  it("finds accounts by the institution's name and country, hiding groups with no match", () => {
    expect(scoped('alpha')).toEqual([['Alpha Bank', 'Netherlands', [3, 4]]]);
    expect(scoped('germany')).toEqual([['Zeta Bank', 'Germany', [1]]]);
    expect(scoped('NL')).toEqual([['Alpha Bank', 'Netherlands', [3, 4]]]);
  });

  it('lists closed accounts in their group only when asked', () => {
    expect(scoped('alpha', true)).toEqual([['Alpha Bank', 'Netherlands', [3, 6, 4]]]);
  });

  it('localizes the country and leaves other kinds without a section', () => {
    expect(searchItems(catalog, false, 'nl').find(item => item.id === 'account:1')?.section?.detail).toBe('Duitsland');
    expect(items.find(item => item.id === 'payee:7')?.section).toBeUndefined();
  });

  // Review round 2 (PR 126): numbers by value, as the Accounts page sorts.
  it('orders numbered institutions and accounts by value', () => {
    const numbered = [account(11, 'Pot 10', [2, 'Bank 10', null]), account(12, 'Pot 2', [2, 'Bank 10', null]),
      account(13, 'Pot 1', [1, 'Bank 9', null])];
    const listed = searchItems(numbered, false, 'en');
    expect(searchSections(sectionOrder(searchResults(listed, createSearchIndex(listed), '', 'account', false, 'en'), 'en'))
      .map(part => [part.section.label, part.items.map(item => item.title)]))
      .toEqual([['Bank 9', ['Pot 1']], ['Bank 10', ['Pot 2', 'Pot 10']]]);
  });
});

describe('category switcher tree ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  const category = (id: number, name: string, type: 'income' | 'expense', parent: number | null = null): SearchCatalogItem => ({
    ...base, kind: 'category', id, name, code: `c${id}`, starter_key: null, currency_code: null, account_kind: type, parent_category_id: parent
  });
  const catalog: SearchCatalogItem[] = [
    category(20, 'Housing', 'expense'),
    category(22, 'Rent', 'expense', 20),
    category(21, 'Energy', 'expense', 20),
    category(23, 'Gas', 'expense', 21),
    category(30, 'Food', 'expense'),
    { ...category(31, 'Old food', 'expense', 30), status: 'archived' as const },
    category(11, 'Salary', 'income'),
    // A parent of another type, a missing parent and a cycle each give a top level.
    category(12, 'Bonus', 'income', 20),
    category(40, 'Orphan', 'expense', 999),
    category(51, 'Cycle b', 'expense', 50),
    category(50, 'Cycle a', 'expense', 51)
  ];
  // Search lays out the tree for what *Include closed and archived* shows.
  const scoped = (query: string, inactive = false) => {
    const items = searchItems(catalog, false, 'en', inactive);
    return searchSections(sectionOrder(searchResults(items, createSearchIndex(items), query, 'category', inactive, 'en'), 'en'))
      .map(part => [part.section.label, part.items.map(item => [item.title, item.depth, item.detail])]);
  };

  it('lists categories as a tree under their type, income first', () => {
    expect(scoped('')).toEqual([
      [m.category_type_income(), [['Bonus', 0, 'c12'], ['Salary', 0, 'c11']]],
      [m.category_type_expense(), [
        ['Food', 0, 'c30'], ['Housing', 0, 'c20'], ['Energy', 1, 'Housing · c21'], ['Gas', 2, 'Housing › Energy · c23'],
        ['Rent', 1, 'Housing · c22'], ['Orphan', 0, 'c40'], ['Cycle a', 0, 'Cycle b · c50'], ['Cycle b', 1, 'Cycle a · c51']
      ]]
    ]);
  });

  it('finds a nested category by its parent path and lists archived ones only when asked', () => {
    expect(scoped('housing energy')).toEqual([[m.category_type_expense(), [['Energy', 1, 'Housing · c21'], ['Gas', 2, 'Housing › Energy · c23']]]]);
    expect(scoped('food')).toEqual([[m.category_type_expense(), [['Food', 0, 'c30']]]]);
    expect(scoped('food', true)).toEqual([[m.category_type_expense(), [['Food', 0, 'c30'], ['Old food', 1, `Food · c31 · ${m.account_status_archived()}`]]]]);
  });

  // Review round 1 (PR 126): order and indent follow the categories shown.
  it('lists an active child of a hidden parent at the top level, keeping its path', () => {
    const restored = [category(60, 'Utilities', 'expense'), { ...category(61, 'Archived home', 'expense'), status: 'archived' as const },
      category(62, 'Water', 'expense', 61)];
    const tree = (inactive: boolean) => {
      const listed = searchItems(restored, false, 'en', inactive);
      return searchSections(sectionOrder(searchResults(listed, createSearchIndex(listed), '', 'category', inactive, 'en'), 'en'))
        .map(part => part.items.map(item => [item.title, item.depth, item.detail]));
    };
    const path = m.search_path_inactive({ name: 'Archived home', status: m.account_status_archived() });
    expect(tree(false)).toEqual([[['Utilities', 0, 'c60'], ['Water', 0, `${path} · c62`]]]);
    expect(tree(true)).toEqual([[['Archived home', 0, `c61 · ${m.account_status_archived()}`], ['Water', 1, `${path} · c62`], ['Utilities', 0, 'c60']]]);
  });

  it('tells an archived category from an active namesake by its status and code', () => {
    const namesakes = [category(70, 'Home', 'expense'), category(71, 'Power', 'expense', 70),
      { ...category(72, 'Power', 'expense', 70), status: 'archived' as const }];
    const details = searchItems(namesakes, false, 'en', true).filter(item => item.title === 'Power').map(item => item.detail);
    expect(details).toEqual(['Home · c71', `Home · c72 · ${m.account_status_archived()}`]);
  });

  // Review round 2 (PR 126): no two options read the same.
  const uncoded = (id: number, name: string, parent: number | null = null) => ({ ...category(id, name, 'expense', parent), code: '' });
  const archived = m.account_status_archived();

  it('marks an archived ancestor in the path, so same-named children of same-named parents differ', () => {
    const twins = [uncoded(80, 'Home'), uncoded(81, 'Water', 80), { ...uncoded(82, 'Home'), status: 'archived' as const }, uncoded(83, 'Water', 82)];
    const details = searchItems(twins, false, 'en').filter(item => item.title === 'Water').map(item => item.detail);
    expect(details).toEqual(['Home', m.search_path_inactive({ name: 'Home', status: archived })]);
  });

  it('numbers same-kind options that still read the same, and only those', () => {
    const spares = [uncoded(90, 'Home'), { ...uncoded(91, 'Spare', 90), status: 'archived' as const },
      { ...uncoded(92, 'Spare', 90), status: 'archived' as const }, uncoded(93, 'Water', 90), { ...base, kind: 'payee' as const, id: 91, name: 'Spare', code: '' }];
    const details = searchItems(spares, false, 'en', true).filter(item => item.objectId !== undefined).map(item => [item.id, item.detail]);
    expect(details).toEqual([
      ['category:90', undefined],
      ['category:91', `Home · ${archived} · ${m.search_object_number({ id: 91 })}`],
      ['category:92', `Home · ${archived} · ${m.search_object_number({ id: 92 })}`],
      ['category:93', 'Home'],
      ['payee:91', undefined]
    ]);
  });

  // Review round 3 (PR 126): what counts is the whole option as it is read,
  // title then detail, spacing, case, accents and invisible characters aside.
  it('numbers options whose whole text reads the same', () => {
    const number = (id: number) => m.search_object_number({ id });
    const readAlike = [uncoded(110, 'Home insurance'), uncoded(111, 'Home  insurance'), { ...uncoded(112, 'Fees'), code: 'invoice' },
      uncoded(113, 'Fees invoice'), uncoded(114, 'Café'), uncoded(115, 'cafe'), uncoded(116, 'Rent'), uncoded(117, 'Water'), uncoded(118, 'Wa\u200Bter'),
      uncoded(130, 'Utilities'), uncoded(131, 'Utilities \u200B'), uncoded(132, '\u200B Utilities')];
    expect(searchItems(readAlike, false, 'en').filter(item => item.objectId !== undefined).map(item => [item.id, item.detail])).toEqual([
      ['category:110', number(110)], ['category:111', number(111)], ['category:112', `invoice · ${number(112)}`],
      ['category:113', number(113)], ['category:114', number(114)], ['category:115', number(115)], ['category:116', undefined],
      ['category:117', number(117)], ['category:118', number(118)],
      ['category:130', number(130)], ['category:131', number(131)], ['category:132', number(132)]
    ]);
  });

  it('numbers an option that reads like another one already numbered', () => {
    const number = (id: number) => m.search_object_number({ id });
    const echoes = [uncoded(120, 'Fees'), uncoded(121, 'Fees'), uncoded(122, `Fees ${number(120)}`)];
    expect(searchItems(echoes, false, 'en').filter(item => item.objectId !== undefined).map(item => [item.title, item.detail])).toEqual([
      ['Fees', number(120)], ['Fees', number(121)], [`Fees ${number(120)}`, number(122)]
    ]);
  });

  // Review round 2 (PR 126): siblings sort as the Categories page sorts them.
  it('orders numbered siblings by value, as the Categories page does', () => {
    const numbered = [uncoded(100, 'Utilities 10'), uncoded(101, 'Utilities 2'), uncoded(102, 'utilities 3')];
    const listed = searchItems(numbered, false, 'en');
    expect(searchSections(sectionOrder(searchResults(listed, createSearchIndex(listed), '', 'category', false, 'en'), 'en'))
      .flatMap(part => part.items.map(item => item.title))).toEqual(['Utilities 2', 'utilities 3', 'Utilities 10']);
  });
});

describe('instrument switcher sections ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  const instrument = (id: number, name: string, held: boolean, status: SearchCatalogItem['status'] = 'active'): SearchCatalogItem => ({
    ...base, kind: 'instrument', id, name, code: `${name.slice(0, 4).toUpperCase()} USD`, starter_key: null, currency_code: null,
    account_kind: '', status, held
  });
  // Tickers stay more than one edit apart: search is fuzzy (bug class 96).
  const catalog = [
    { ...instrument(1, 'Zeta Fund', true), code: 'XQZW USD' },
    instrument(2, 'Alpha Shares', false),
    instrument(3, 'Beta Index', true),
    instrument(4, 'Gamma Bond', false),
    instrument(5, 'Delta Old', false, 'archived'),
    // A held partial match for the exact name of a not-held one.
    { ...instrument(7, 'Alpha Shares Plus', true), code: 'KPLQ USD' },
    // An account is never held, whatever its balance.
    { ...base, id: 6, name: 'Alpha Shares brokerage', starter_key: null, currency_code: null }
  ];
  const items = searchItems(catalog, false, 'en');
  const index = createSearchIndex(items);
  // As the search dialog draws them: `shownResults` browses whole sections in
  // their order and places a typed query's sections at their best match
  // (PR 131 review).
  const scoped = (query: string, inactive = false) =>
    searchSections(shownResults(searchResults(items, index, query, 'instrument', inactive, 'en'), 10,
      { sectioned: true, typed: normalizeSearch(query) !== '', locale: 'en' }))
      .map(part => [part.section.label, part.items.map(item => item.objectId)]);

  it('browses held instruments first, then the rest, each by name', () => {
    expect(scoped('')).toEqual([
      [m.search_instruments_held(), [7, 3, 1]],
      [m.search_instruments_not_held(), [2, 4]]
    ]);
  });

  it('lists an archived instrument under Not held only once Show closed is on', () => {
    expect(scoped('', true)).toEqual([
      [m.search_instruments_held(), [7, 3, 1]],
      [m.search_instruments_not_held(), [2, 5, 4]]
    ]);
  });

  it('draws a typed query best match first, so Enter takes an exact not-held name over a held partial match', () => {
    expect(scoped('Alpha Shares')).toEqual([
      [m.search_instruments_not_held(), [2]],
      [m.search_instruments_held(), [7]]
    ]);
    expect(scoped('Alpha Shares Plus')).toEqual([[m.search_instruments_held(), [7]]]);
  });

  it('keeps the sections for a typed query, matching the symbol too', () => {
    expect(scoped('gamm')).toEqual([[m.search_instruments_not_held(), [4]]]);
    expect(scoped('xqzw')).toEqual([[m.search_instruments_held(), [1]]]);
  });

  it('gives accounts no instrument section', () => {
    expect(items.find(item => item.id === 'account:6')?.section?.key).not.toMatch(/^instrument:/);
  });
});
