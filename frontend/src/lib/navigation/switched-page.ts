import type { ReadonlyURLSearchParams } from '$app/state';
import { parseTransactionFilters, writeTransactionFilters, type TransactionQueryFilters } from '#lib/transactions/transaction-url-filters.ts';

// The object switcher ([#19](https://github.com/Rekenraam/rekenraam/issues/19)) reopens the current page for another object,
// keeping the filters that page offers for every object of its kind. Anything
// else on the URL belongs to the object being left, such as a create request,
// and is dropped. Pass the shallow URL, where these pages write their filters.
type Current = { searchParams: ReadonlyURLSearchParams };

function switchedHref(path: string, current: Current, keep: (keyof TransactionQueryFilters)[]): string {
  const filters = parseTransactionFilters(current.searchParams);
  const kept = Object.fromEntries(keep.map(key => [key, filters[key]])) as TransactionQueryFilters;
  const query = writeTransactionFilters(new URLSearchParams(), kept).toString();
  return `${path}${query ? `?${query}` : ''}`;
}

/** Another account's register, keeping its lifecycle and date range. */
export function switchedRegisterHref(current: Current, accountID: number): string {
  return switchedHref(`/app/ledger/accounts/${accountID}/register`, current, ['status', 'afterDate', 'beforeDate']);
}

/** Another category's transactions, keeping their lifecycle, text search and date range. */
export function switchedCategoryHref(current: Current, categoryID: number): string {
  return switchedHref(`/app/ledger/categories/${categoryID}`, current, ['status', 'q', 'afterDate', 'beforeDate']);
}

/** Another instrument's activity, keeping its lifecycle, text search and date range. */
export function switchedInstrumentHref(current: Current, commodityID: number): string {
  return switchedHref(`/app/investments/instruments/${commodityID}`, current, ['status', 'q', 'afterDate', 'beforeDate']);
}
