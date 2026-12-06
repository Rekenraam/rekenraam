import { describe, expect, it } from 'vitest';
import type { HomeLayout, HomeLayoutAccount } from '#lib/api/home.ts';
import { m } from '#lib/paraglide/messages.js';
import { home } from './home-fixture.ts';
import { layoutAccountOptionLabel, sameFigureScopes } from './layout-model.ts';

function configuredLayout(): HomeLayout {
  const layout = home().personalization.layout;
  layout.account_id = 21;
  layout.account_set = { name: 'Cash accounts', account_ids: [21, 22] };
  layout.widget_options.spending = { account_ids: [23] };
  return layout;
}

describe('sameFigureScopes', () => {
  it('reuses figures across presentation changes and a switch to an already valued headline', () => {
    const before = configuredLayout();
    const after = structuredClone(before);
    after.headline = 'account_set';
    after.account_set!.name = 'Everyday accounts';
    after.shortcuts.reverse();
    after.widgets.reverse();
    after.widget_options.spending!.size = 'wide';
    after.widget_options.cashflow = { period: 'this_month' };
    after.show_review = !after.show_review;
    expect(sameFigureScopes(before, after)).toBe(true);
  });

  it.each<[string, (layout: HomeLayout) => void]>([
    ['a different headline account', layout => { layout.account_id = 22; }],
    ['removing the headline account', layout => { delete layout.account_id; }],
    ['different named set membership', layout => { layout.account_set!.account_ids = [21, 23]; }],
    ['removing the named set', layout => { delete layout.account_set; }],
    ['a different Spending account', layout => { layout.widget_options.spending!.account_ids = [24]; }],
    ['returning Spending to all accounts', layout => { layout.widget_options.spending!.account_ids = []; }],
    ['a different Cashflow period', layout => { layout.widget_options.cashflow = { period: 'last_month' }; }]
  ])('refreshes figures for %s', (_, change) => {
    const before = configuredLayout();
    const after = structuredClone(before);
    change(after);
    expect(sameFigureScopes(before, after)).toBe(false);
    expect(sameFigureScopes(after, before)).toBe(false);
  });
});

describe('layoutAccountOptionLabel', () => {
  it('never tells the starter cash account apart by the code the server gave it', () => {
    const cash = m.accounts_starter_cash_name({ currency: 'USD' });
    const starter: HomeLayoutAccount = { id: 4, name: '', code: 'cash:USD', starter_key: 'cash', currency_code: 'USD' };
    const owners: HomeLayoutAccount = { id: 5, name: cash, code: '' };
    const list = [starter, owners];
    const number = (id: number) => m.search_object_number({ id });
    expect(list.map(item => layoutAccountOptionLabel(item, list))).toEqual([`${cash} (${number(4)})`, `${cash} (${number(5)})`]);
  });
});
