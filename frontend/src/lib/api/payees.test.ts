import { describe, expect, it } from 'vitest';
import { payeeSuggestionsQueryKey, payeeSuggestionsQueryOptions, recentPayeesQueryOptions } from './payees.ts';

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
