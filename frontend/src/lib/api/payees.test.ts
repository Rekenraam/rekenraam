import { describe, expect, it } from 'vitest';
import { payeesQueryKey, payeeSuggestionsQueryOptions, recentPayeesQueryOptions } from './payees.ts';

describe('recent payees for an empty field (#182)', () => {
  it('sits under the payee key, so the refresh after a write reaches it', () => {
    expect(recentPayeesQueryOptions(true).queryKey.slice(0, payeesQueryKey.length)).toEqual([...payeesQueryKey]);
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
