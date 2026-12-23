import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/svelte-query';
import { attentionQueryKey } from '#lib/api/attention.ts';
import { importConnectionsQueryKey } from '#lib/api/connections.ts';
import { importMutationQueryKeys, invalidateImportReads } from './invalidate.ts';

describe('invalidateImportReads', () => {
  it('marks attention, Home, connection, import, Ledger and Payees reads stale', async () => {
    const client = new QueryClient();
    for (const key of importMutationQueryKeys) client.setQueryData([...key, 'child'], 1);
    client.setQueryData(['api', 'unrelated'], 1);
    await invalidateImportReads(client);
    for (const key of importMutationQueryKeys) expect(client.getQueryState([...key, 'child'])?.isInvalidated).toBe(true);
    expect(client.getQueryState(['api', 'unrelated'])?.isInvalidated).toBe(false);
    expect(importMutationQueryKeys.map(key => key.join('/'))).toEqual(
      expect.arrayContaining(['api/attention', 'api/home', 'api/import-connections', 'api/import-batches', 'api/import-dividends', 'api/ledger', 'api/payee-directory'])
    );
  });

  it('discards a read that started before the write', async () => {
    const client = new QueryClient();
    const key = [...attentionQueryKey];
    let answer!: (value: string) => void;
    const older = client.fetchQuery({
      queryKey: key, queryFn: () => new Promise<string>((resolve) => { answer = resolve; }), staleTime: 10_000
    }).catch((error: unknown) => error);

    await invalidateImportReads(client);
    answer('the count before the write');
    await older;

    expect(client.getQueryData(key)).toBeUndefined();
    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  });

  it('waits only for the reads it is asked to wait for', async () => {
    const started: string[] = [];
    const client = {
      cancelQueries: async () => {},
      invalidateQueries: (filters?: { queryKey?: readonly unknown[] }) => {
        const key = filters?.queryKey?.join('/') ?? '';
        started.push(key);
        return key === 'api/attention' ? new Promise<void>(() => {}) : Promise.resolve();
      }
    };

    await invalidateImportReads(client, [importConnectionsQueryKey]);

    expect(started).toEqual(importMutationQueryKeys.map((key) => key.join('/')));
  });
});
