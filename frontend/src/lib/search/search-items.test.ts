import { describe, expect, it } from 'vitest';
import type { SearchCatalogItem } from '#lib/api/search.ts';
import { builtinCategoryLabel } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';
import { searchItems } from './search-items.ts';
import { createSearchIndex, searchResults, searchSections, sectionOrder } from './search-model.ts';

const base: SearchCatalogItem = { kind: 'account', id: 9, name: '', code: 'cash:USD', builtin_key: '', starter_key: 'cash', currency_code: 'USD',
  status: 'active', account_kind: 'cash', institution_id: null, institution_name: null, institution_country_code: null };

function title(item: SearchCatalogItem): string | undefined {
  return searchItems([item], false).find((result) => result.id === `${item.kind}:${item.id}`)?.title;
}

describe('search catalog titles', () => {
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
});
