import { getAccountReconciliation, getReconciliationSession, type ReconciliationSessionResponse } from '#lib/api/reconciliation.ts';

/**
 * Reads a saved session before Resume or Return opens it, with whether it can
 * still be finished: another client can finish a different statement after the
 * list loaded, and Finish then refuses this one. The lookup is read first, so
 * an open session is always in it. Both are requests of their own, not the
 * cache's fetches, which another refresh can cancel.
 *
 * The lookup never goes into the cache. It covers every session of the
 * account, and this session's queue does not hold back the others: one
 * discarded meanwhile would come back to the list. A caller that finds a stale
 * start invalidates the account's query instead.
 *
 * Call it in the session's queue.
 */
export async function readSessionToOpen(accountID: number, sessionID: number): Promise<{ session: ReconciliationSessionResponse; startIsCurrent: boolean }> {
  const lookup = await getAccountReconciliation(accountID);
  const session = await getReconciliationSession(sessionID);
  return { session, startIsCurrent: lookup.open_sessions.find((open) => open.id === sessionID)?.start_is_current ?? true };
}
