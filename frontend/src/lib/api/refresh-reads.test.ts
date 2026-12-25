import { QueryClient, QueryObserver } from '@tanstack/svelte-query';
import { describe, expect, it, vi } from 'vitest';
import { refreshReads } from './refresh-reads.ts';

const key = ['api', 'ledger'] as const;
const queryKey = [...key, 'overview'];

/** A read whose answers the test gives, in the order the reads were sent. */
function heldRead() {
  const answers: ((value: string) => void)[] = [];
  return { answers, queryFn: () => new Promise<string>((resolve) => { answers.push(resolve); }) };
}

describe('refreshReads', () => {
  // https://github.com/Rekenraam/rekenraam/issues/301
  it('sends a new read when a first load on screen started before the write', async () => {
    const client = new QueryClient();
    const { answers, queryFn } = heldRead();
    const shown: unknown[] = [];
    const observer = new QueryObserver(client, { queryKey, queryFn, staleTime: Infinity });
    const stop = observer.subscribe((result) => { shown.push(result.data); });
    expect(answers).toHaveLength(1);

    const refreshed = refreshReads(client, key);
    // A screen that asks for its own refresh as well shares the new read.
    const own = observer.refetch();
    answers[0]!('before the write');
    await vi.waitFor(() => expect(answers).toHaveLength(2));
    answers[1]!('after the write');
    await refreshed;

    expect((await own).data).toBe('after the write');
    expect(observer.getCurrentResult()).toMatchObject({ data: 'after the write', isError: false });
    expect(shown).not.toContain('before the write');
    expect(answers).toHaveLength(2);
    stop();
  });

  it.each([
    ['a first load', undefined],
    ['a refetch', 'cached']
  ])('discards %s that nothing on screen uses and leaves the read stale', async (_, cached) => {
    const client = new QueryClient();
    if (cached) client.setQueryData(queryKey, cached);
    const { answers, queryFn } = heldRead();
    const older = client.fetchQuery({ queryKey, queryFn, staleTime: 0 }).catch(() => undefined);

    void refreshReads(client, key);
    // Marked at once: a view that opens next must not take the cache as fresh.
    expect(client.getQueryState(queryKey)?.isInvalidated).toBe(true);
    answers[0]!('before the write');
    await older;

    expect(client.getQueryData(queryKey)).toBe(cached);
    expect(client.getQueryState(queryKey)).toMatchObject({ isInvalidated: true, fetchStatus: 'idle' });
  });

  it('gives whoever waits for a running refetch the newer answer', async () => {
    const client = new QueryClient();
    client.setQueryData(queryKey, 'cached');
    const { answers, queryFn } = heldRead();
    const observer = new QueryObserver(client, { queryKey, queryFn, staleTime: Infinity });
    const stop = observer.subscribe(() => {});
    const waiting = observer.refetch();

    const refreshed = refreshReads(client, key);
    await vi.waitFor(() => expect(answers).toHaveLength(2));
    answers[0]!('before the write');
    answers[1]!('after the write');
    await refreshed;

    expect((await waiting).data).toBe('after the write');
    stop();
  });

  it('leaves reads under other keys alone', async () => {
    const client = new QueryClient();
    client.setQueryData(['api', 'unrelated'], 'cached');
    await refreshReads(client, key);
    expect(client.getQueryState(['api', 'unrelated'])?.isInvalidated).toBe(false);
  });
});
