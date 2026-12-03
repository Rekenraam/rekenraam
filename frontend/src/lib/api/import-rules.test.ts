import { QueryClient } from '@tanstack/svelte-query';
import { describe, expect, it } from 'vitest';
import { changesImportRuleTargets, importRulesQueryKey, refreshImportRules } from './import-rules';

// PR 118 review: a tag or category archived from its own page left a cached
// Rules view showing the target as active, because only payee writes
// refreshed the rules.
describe('changesImportRuleTargets', () => {
  it('refreshes rules after writes to the records a rule can target', () => {
    for (const path of [
      '/api/v1/payees/7/archive',
      '/api/v1/payees/7',
      '/api/v1/tags/9/archive',
      '/api/v1/tags/9/restore',
      '/api/v1/tags/9',
      '/api/v1/categories/3/disable',
      '/api/v1/categories/3/restore',
      '/api/v1/categories/3'
    ]) {
      expect(changesImportRuleTargets(path), path).toBe(true);
    }
  });

  it('leaves rules alone for unrelated writes', () => {
    for (const path of ['/api/v1/transactions', '/api/v1/accounts/4/archive', '/api/v1/imports/2', '/api/v1/tagsets']) {
      expect(changesImportRuleTargets(path), path).toBe(false);
    }
  });
});

// PR 118 review, round 2: a read in flight when a target is archived saw the
// target before the write. Left to land after the invalidation it marked the
// rules fresh, so a returning Rules view showed the archived target active.
describe('refreshImportRules', () => {
  it('discards an older read still in flight and leaves the rules stale', async () => {
    const queryClient = new QueryClient();
    let answer!: (value: string) => void;
    const older = queryClient.fetchQuery({
      queryKey: importRulesQueryKey,
      queryFn: () => new Promise<string>((resolve) => { answer = resolve; }),
      staleTime: 10_000
    }).catch((error: unknown) => error);

    await refreshImportRules(queryClient);
    answer('rules as they were before the write');
    await older;

    const state = queryClient.getQueryState(importRulesQueryKey);
    expect(queryClient.getQueryData(importRulesQueryKey)).toBeUndefined();
    expect(state?.fetchStatus).toBe('idle');
    expect(state?.isInvalidated).toBe(true);
  });
});
