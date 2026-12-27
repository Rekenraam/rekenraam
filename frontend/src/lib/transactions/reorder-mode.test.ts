import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/svelte-query';
import { transactionWriteReadKeys } from './invalidate.ts';
import { ReorderMode } from './reorder-mode.svelte.ts';

describe('ReorderMode', () => {
  it('refreshes every read a move to another day changes, budgets and reports included', async () => {
    const client = new QueryClient();
    for (const key of transactionWriteReadKeys) client.setQueryData(key, {});

    await new ReorderMode(client).move(async () => undefined);

    for (const key of transactionWriteReadKeys) expect(client.getQueryState(key)?.isInvalidated, JSON.stringify(key)).toBe(true);
  });
});
