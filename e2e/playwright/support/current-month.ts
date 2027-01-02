import type { Page } from '@playwright/test';
import { apiJSON, csrfTokenFor, ownerToday } from './api';
import { addDays } from './dates';

/**
 * Adds activity in the owner's current month to a seeded reference book.
 *
 * The book's own dates are fixed and end in March 2026, because its register
 * is an oracle for dated reads. Home and the Planning and Reports overviews
 * always show the current month and take no period, so on the book alone they
 * only ever render their empty text. A sweep that wants their figures calls
 * this after `seedReferenceBook`; the fixture itself stays as it is.
 *
 * Everything is dated today, the one day of the current month that is never in
 * the future. Only for a book nothing else reads current figures from.
 *
 * In dollars, on a book that reports in them, by hand:
 *  - spending: 84.35 + 62.40 = 146.75 EUR at 1.20, and 18.90, is 195.00;
 *  - operating net of the liquid accounts (the dinner is on the card):
 *    2500.00 - 84.35 = 2415.65 EUR at 1.20, less 18.90, is 2879.88;
 *  - budget: 250.00 EUR of targets less 146.75 leaves 103.25 EUR;
 *  - net worth: EUR 7055.65 checking, 500.00 savings, 160.00 emergency fund and
 *    -87.40 card are 7628.25, at 1.20 is 9153.90; with 2773.10 of dollar cash,
 *    13.5 REF at 70.00 and 6 SHRT short at 40.00, it is 12632.00.
 */
export async function seedCurrentMonth(page: Page, ids: Map<string, number>): Promise<void> {
  const today = await ownerToday(page);
  const id = (key: string): number => {
    const value = ids.get(key);
    if (value === undefined) throw new Error(`the reference book has no ${key}`);
    return value;
  };
  const write = async (method: 'POST' | 'PUT', path: string, body: unknown) =>
    apiJSON(page, method, path, await csrfTokenFor(page), body);
  /** Moves `cents` out of `from` and into `to`. */
  const move = (description: string, from: string, to: string, currency: string, cents: number) =>
    write('POST', '/api/v1/transactions', {
      transaction_date: today, description,
      journal_entries: [{ entry_date: today, postings: [
        { account_id: id(from), commodity_id: id(currency), quantity_value: String(-cents), quantity_scale: 2 },
        { account_id: id(to), commodity_id: id(currency), quantity_value: String(cents), quantity_scale: 2 }
      ] }]
    });
  const target = (category: string, cents: number) =>
    write('PUT', `/api/v1/budgets/targets/${id(category)}/${id('EUR')}`, {
      period_start: `${today.slice(0, 7)}-01`, quantity_value: String(cents), quantity_scale: 2,
      change_reason: 'current month'
    });

  await move('This month salary', 'salary', 'checking', 'EUR', 250_000);
  await move('This month groceries', 'checking', 'groceries', 'EUR', 8_435);
  await move('This month dinner', 'card', 'dining', 'EUR', 6_240);
  // A second currency, so a page that converts or lists per currency has both.
  await move('This month travel', 'usd_checking', 'travel', 'USD', 1_890);
  // One category within its target and one over it.
  await target('groceries', 20_000);
  await target('dining', 5_000);
  // The book's prices stop in March 2026 too, and net worth is withheld while
  // one it needs is more than a week old. The sweep's book reports in dollars,
  // and a rate is never inverted, so the euro is the one that needs a price.
  for (const [base, value, scale] of [['EUR', '120', 2], ['REF', '700000', 4], ['SHRT', '400000', 4]] as const) {
    await write('POST', '/api/v1/pricing/manual', {
      base_commodity_id: id(base), quote_commodity_id: id('USD'), valuation_date: today,
      price_value: value, price_scale: scale, base_quantity_value: '1', base_quantity_scale: 0,
      reason: 'current month'
    });
  }
  // The book's own template is archived; this one gives Recurring and Forecast a next date.
  await write('POST', '/api/v1/recurring/templates', {
    name: 'This month rent', frequency: 'monthly', day_of_month: 1, starts_on: addDays(today, 1), lead_days: 0,
    description: 'Rent', postings: [
      { account_id: id('checking'), commodity_id: id('EUR'), quantity_value: '-90000', quantity_scale: 2 },
      { account_id: id('travel'), commodity_id: id('EUR'), quantity_value: '90000', quantity_scale: 2 }
    ]
  });
}
