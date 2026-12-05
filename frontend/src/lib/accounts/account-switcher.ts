import type { ReadonlyURLSearchParams } from '$app/state';
import { parseTransactionFilters, writeTransactionFilters } from '#lib/transactions/transaction-url-filters.ts';

/**
 * The register of another account, keeping what applies to every register:
 * its lifecycle and date range ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). Anything else on the URL belongs to the
 * account being left, such as a create request, and is dropped. Pass the
 * shallow URL, where the register writes its filters.
 */
export function switchedRegisterHref(current: { searchParams: ReadonlyURLSearchParams }, accountID: number): string {
  const { status, afterDate, beforeDate } = parseTransactionFilters(current.searchParams);
  const query = writeTransactionFilters(new URLSearchParams(), { status, afterDate, beforeDate }).toString();
  return `/app/ledger/accounts/${accountID}/register${query ? `?${query}` : ''}`;
}
