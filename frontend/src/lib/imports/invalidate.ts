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

export async function invalidateImportReads(queryClient: QueryClient): Promise<void> {
  await Promise.all(importMutationQueryKeys.map((queryKey) => queryClient.invalidateQueries({ queryKey })));
}
