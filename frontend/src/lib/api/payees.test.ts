import { QueryClient } from '@tanstack/svelte-query';
import { describe, expect, it } from 'vitest';
import {
  importPayeeLookupQueryKey, payeeSuggestionsQueryKey, refreshesPayeeSuggestions, payeeSuggestionsQueryOptions, recentPayeesQueryOptions, refreshPayeeSuggestions
} from './payees.ts';

describe('recent payees for an empty field (#182)', () => {
  it('sits with the typed suggestions under the key every write refreshes', () => {
    const prefix = (key: readonly unknown[]) => key.slice(0, payeeSuggestionsQueryKey.length);
    expect(prefix(recentPayeesQueryOptions(true).queryKey)).toEqual([...payeeSuggestionsQueryKey]);
    expect(prefix(payeeSuggestionsQueryOptions('al').queryKey)).toEqual([...payeeSuggestionsQueryKey]);
  });

  it('never shares a key with typed suggestions, whatever was typed', () => {
    const recent = recentPayeesQueryOptions(true).queryKey;
    for (const typed of ['recent', '', 'suggestions']) {
      expect(payeeSuggestionsQueryOptions(typed).queryKey).not.toEqual(recent);
    }
  });

  it('loads only when asked', () => {
    expect(recentPayeesQueryOptions(false).enabled).toBe(false);
    expect(recentPayeesQueryOptions(true).enabled).toBe(true);
  });
});

// #182 review: a recent-list read started before a payee's first use landed
// after the shell's refresh and kept the list without that payee.
describe('refreshPayeeSuggestions', () => {
  it('discards an older read still in flight and leaves the suggestions stale', async () => {
    const queryClient = new QueryClient();
    const { queryKey } = recentPayeesQueryOptions(true);
    let answer!: (value: string[]) => void;
    const older = queryClient.fetchQuery({
      queryKey,
      queryFn: () => new Promise<string[]>((resolve) => { answer = resolve; }),
      staleTime: 30_000
    }).catch((error: unknown) => error);

    await refreshPayeeSuggestions(queryClient);
    answer(['the recent payees before the write']);
    await older;

    const state = queryClient.getQueryState(queryKey);
    expect(queryClient.getQueryData(queryKey)).toBeUndefined();
    expect(state?.fetchStatus).toBe('idle');
    expect(state?.isInvalidated).toBe(true);
  });
});

// #182 review, round 3: import review kept its ranking after a transaction
// save, because its lookups sat outside the key every write refreshes.
describe('import review payee lookups', () => {
  it('are refreshed with the other suggestions after a write', async () => {
    const queryClient = new QueryClient();
    const key = importPayeeLookupQueryKey('al');
    queryClient.setQueryData(key, ['the ranking before the write']);

    await refreshPayeeSuggestions(queryClient);

    expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true);
  });

  it('never share a key with typed or recent suggestions', () => {
    const lookup = importPayeeLookupQueryKey('recent');
    expect(lookup).not.toEqual(recentPayeesQueryOptions(true).queryKey);
    expect(lookup).not.toEqual(payeeSuggestionsQueryOptions('recent').queryKey);
    expect(lookup.slice(0, payeeSuggestionsQueryKey.length)).toEqual([...payeeSuggestionsQueryKey]);
  });
});

describe('refreshesPayeeSuggestions', () => {
  it('refreshes after writes that can change use', () => {
    for (const [method, path] of [
      ['POST', '/api/v1/transactions'],
      ['PATCH', '/api/v1/transactions/4'],
      ['POST', '/api/v1/transactions/4/void'],
      ['POST', '/api/v1/imports/2/commit'],
      ['POST', '/api/v1/payees/7/merge']
    ]) {
      expect(refreshesPayeeSuggestions(method, path), `${method} ${path}`).toBe(true);
    }
  });

  it('leaves a payee create to the caller that refreshes after placing it', () => {
    expect(refreshesPayeeSuggestions('POST', '/api/v1/payees')).toBe(false);
  });
});
