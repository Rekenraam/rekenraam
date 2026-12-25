import type { QueryClient } from '@tanstack/svelte-query';
import { refreshReads } from '#lib/api/refresh-reads.ts';
import {
  cashInLieuLotsQueryKey, incomeCoverageQueryKey, investmentCorrectionChainQueryKey, investmentGainsQueryKey, investmentInstrumentsQueryKey,
  investmentLotsQueryKey, investmentSplitsQueryKey
} from '#lib/api/investments.ts';
import { transactionWriteReadKeys } from '#lib/transactions/invalidate.ts';

// Every read an investment write or an import commit can change: those of any
// transaction (dividends and imported spending reach Budgets), and its own. A correction or reversal can
// restate earlier lots and realized gains (replay), and an import can create
// instruments, so one list serves every investment mutation (T-138).
export const investmentMutationQueryKeys = [
  ...transactionWriteReadKeys,
  investmentSplitsQueryKey,
  investmentLotsQueryKey,
  cashInLieuLotsQueryKey,
  investmentGainsQueryKey,
  investmentInstrumentsQueryKey,
  investmentCorrectionChainQueryKey,
  incomeCoverageQueryKey
] as const;

export async function invalidateInvestmentReads(queryClient: QueryClient): Promise<void> {
  await Promise.all(investmentMutationQueryKeys.map((queryKey) => refreshReads(queryClient, queryKey)));
}
