import type { QueryClient, QueryKey } from '@tanstack/svelte-query';

/**
 * Refreshes every read under a key after a write that can change it.
 *
 * `invalidateQueries` alone is not enough. It replaces a running refetch of
 * data on screen, but joins a first load that is still running, and leaves a
 * read that nothing on screen uses to finish. Those were answered from before
 * the write, and the late answer then counts as fresh: an account created
 * while the list was loading stayed out of it
 * (https://github.com/Rekenraam/rekenraam/issues/301). So those reads are
 * cancelled first. A refetch on screen is not: whoever waits for it would get
 * the old data back instead of the newer answer.
 *
 * Both steps take effect before this returns, so a view that opens next never
 * finds the older data marked fresh. The promise settles with the new reads.
 */
export function refreshReads(
  queryClient: Pick<QueryClient, 'cancelQueries' | 'invalidateQueries'>,
  queryKey: QueryKey
): Promise<void> {
  void queryClient.cancelQueries({
    queryKey,
    predicate: (query) => query.state.data === undefined || !query.isActive()
  });
  return queryClient.invalidateQueries({ queryKey });
}
