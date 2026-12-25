import { QueryClient } from '@tanstack/svelte-query';
import { describe, expect, it } from 'vitest';
import { forecastQueryKey } from '#lib/api/forecast.ts';
import {
  cashInLieuLotsQueryKey, incomeCoverageQueryKey, investmentCorrectionChainQueryKey, investmentGainsQueryKey, investmentInstrumentsQueryKey,
  investmentLotsQueryKey, investmentPositionsQueryKey, investmentReturnsQueryKey, investmentSplitsQueryKey
} from '#lib/api/investments.ts';
import { netWorthSeriesQueryOptions } from '#lib/api/reports.ts';
import { planningOverviewQueryOptions, reportsOverviewQueryOptions } from '#lib/api/section-overviews.ts';
import { accountRegisterQueryKey, transactionsQueryKey } from '#lib/api/transactions.ts';
import { transactionWriteReadKeys } from '#lib/transactions/invalidate.ts';
import { invalidateInvestmentReads, investmentMutationQueryKeys } from './invalidate';

describe('invalidateInvestmentReads', () => {
  it('marks the canonical net-worth report stale after investment entry', async () => {
    const client = new QueryClient();
    const netWorth = netWorthSeriesQueryOptions({ startDate: '2026-10-01', endDate: '2026-10-31', bucket: 'month' }).queryKey;
    client.setQueryData(netWorth, {});

    await invalidateInvestmentReads(client);

    expect(client.getQueryState(netWorth)?.isInvalidated).toBe(true);
  });

  it('covers every read an ordinary transaction changes: an import commit posts spending too', () => {
    expect(investmentMutationQueryKeys).toEqual(expect.arrayContaining([...transactionWriteReadKeys]));
  });

  it('marks both section overviews stale after investment entry', async () => {
    const client = new QueryClient();
    const keys = [planningOverviewQueryOptions('2026-10-31').queryKey, reportsOverviewQueryOptions('2026-10-31').queryKey];
    for (const queryKey of keys) client.setQueryData(queryKey, {});

    await invalidateInvestmentReads(client);

    for (const queryKey of keys) expect(client.getQueryState(queryKey)?.isInvalidated).toBe(true);
  });

  it('discards a gains report read before the investment entry was saved', async () => {
    const client = new QueryClient();
    const queryKey = [...investmentGainsQueryKey, 'statement'];
    let answer!: (value: string) => void;
    const older = client.fetchQuery({
      queryKey, queryFn: () => new Promise<string>((resolve) => { answer = resolve; }), staleTime: 10_000
    }).catch(() => undefined);

    await invalidateInvestmentReads(client);
    answer('gains before the entry');
    await older;

    expect(client.getQueryData(queryKey)).toBeUndefined();
    expect(client.getQueryState(queryKey)?.isInvalidated).toBe(true);
  });

  it('invalidates every read an investment write can restate, including gains', async () => {
    const invalidated: unknown[] = [];
    const queryClient = {
      cancelQueries: async () => {},
      invalidateQueries: async (filters: { queryKey: unknown }) => { invalidated.push(filters.queryKey); }
    } as unknown as QueryClient;

    await invalidateInvestmentReads(queryClient);

    expect(invalidated).toEqual(expect.arrayContaining([
      cashInLieuLotsQueryKey, investmentGainsQueryKey, investmentPositionsQueryKey, investmentLotsQueryKey,
      investmentInstrumentsQueryKey, investmentCorrectionChainQueryKey, investmentSplitsQueryKey,
      forecastQueryKey, transactionsQueryKey, accountRegisterQueryKey, incomeCoverageQueryKey, investmentReturnsQueryKey
    ]));
  });
});
