import type { QueryClient } from '@tanstack/svelte-query';
import { attentionQueryKey } from '#lib/api/attention.ts';
import { importConnectionsQueryKey } from '#lib/api/connections.ts';
import { homeQueryKey } from '#lib/api/home.ts';
import { importHistoryQueryKey, importDividendReviewsQueryKey } from '#lib/api/imports.ts';
import { ledgerQueryKey } from '#lib/api/ledger.ts';
import { payeeDirectoryQueryKey } from '#lib/api/payees.ts';

// Import writes go through raw fetch (multipart uploads and the import
// helpers), so the shell's apiClient write middleware never sees them. Every
// import write therefore refreshes the reads that count or list import work
// itself: attention and Home's summaries, the connection list and its last
// fetch, the batch history, the global Dividends queue, Ledger reads, and
// payee usage. Adding, changing or deleting a connection is one of those
// writes (https://github.com/Rekenraam/rekenraam/issues/252).
export const importMutationQueryKeys = [
  attentionQueryKey,
  homeQueryKey,
  importConnectionsQueryKey,
  importHistoryQueryKey,
  importDividendReviewsQueryKey,
  ledgerQueryKey,
  payeeDirectoryQueryKey
] as const;

/**
 * Refreshes every import read. A read still in flight saw the book before the
 * write; left alone it would answer afterwards and count as fresh, so it is
 * cancelled first (validate-and-ship bug class 95).
 *
 * Resolves when the reads under `waitFor` have settled, by default all. A page
 * that needs only its own list names it: the shared counts can take longer.
 */
export async function invalidateImportReads(
  queryClient: Pick<QueryClient, 'cancelQueries' | 'invalidateQueries'>,
  waitFor: readonly (typeof importMutationQueryKeys)[number][] = importMutationQueryKeys
): Promise<void> {
  const reads = new Map(importMutationQueryKeys.map((queryKey) => [queryKey, refreshRead(queryClient, queryKey)]));
  await Promise.all(waitFor.map((queryKey) => reads.get(queryKey)));
}

async function refreshRead(
  queryClient: Pick<QueryClient, 'cancelQueries' | 'invalidateQueries'>,
  queryKey: (typeof importMutationQueryKeys)[number]
): Promise<void> {
  await queryClient.cancelQueries({ queryKey });
  await queryClient.invalidateQueries({ queryKey });
}
