import type { QueryClient } from '@tanstack/svelte-query';
import {
  accountReconciliationQueryOptions,
  getAccountReconciliation,
  getReconciliationSession,
  type ReconciliationSessionResponse
} from '#lib/api/reconciliation.ts';

/**
 * Reads a saved session before Resume or Return opens it, with whether it can
 * still be finished: another client can finish a different statement after the
 * list loaded, and Finish then refuses this one. The lookup is read first, so
 * an open session is always in it. Both are requests of their own, not the
 * cache's fetches, which another refresh can cancel. The lookup replaces the
 * cached one only for an open session: dropping the row of a closed one is
 * left to the caller, which announces the result first.
 *
 * Call it in the session's queue.
 */
export async function readSessionToOpen(
  queryClient: Pick<QueryClient, 'cancelQueries' | 'setQueryData'>,
  accountID: number,
  sessionID: number
): Promise<{ session: ReconciliationSessionResponse; startIsCurrent: boolean }> {
  const lookup = await getAccountReconciliation(accountID);
  const session = await getReconciliationSession(sessionID);
  if (session.status === 'open') {
    const { queryKey } = accountReconciliationQueryOptions(accountID);
    await queryClient.cancelQueries({ queryKey, exact: true });
    queryClient.setQueryData(queryKey, lookup);
  }
  return { session, startIsCurrent: lookup.open_sessions.find((open) => open.id === sessionID)?.start_is_current ?? true };
}
