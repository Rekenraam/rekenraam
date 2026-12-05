import { describe, expect, it, vi } from 'vitest';
import { applePlatform, createSearchIndex, searchResults, normalizeSearch, searchShortcut, searchShortcutHint, shownResults, type SearchResult } from './search-model.ts';

const items: SearchResult[] = [
  { id: 'a2', group: 'account', title: 'Café savings' },
  { id: 'a1', group: 'account', title: 'Café' },
  { id: 'a3', group: 'account', title: 'Old Café', inactive: true },
  { id: 'p', group: 'page', title: 'Café report' },
  { id: 'transactions', group: 'page', title: 'Transactions' },
  { id: 'c', group: 'category', title: 'Food', keywords: 'Café' },
  { id: 'i', group: 'instrument', title: 'ACME.B', detail: 'ACMB' },
  { id: 'cmd', group: 'command', title: 'Add transaction' }
];
const index = createSearchIndex(items);

describe('shared search ranking and grouping', () => {
  it('recognizes slash on layouts requiring Shift, and preserves modified/composing shortcuts', () => {
    const event = (overrides: Partial<KeyboardEvent>) => ({ key: '/', target: null, ...overrides }) as KeyboardEvent;
    expect(searchShortcut(event({ shiftKey: true }))).toBe(true);
    expect(searchShortcut(event({ key: 'k', ctrlKey: true }))).toBe(true);
    expect(searchShortcut(event({ key: 'k', metaKey: true }))).toBe(true);
    for (const overrides of [{ altKey: true }, { isComposing: true }, { repeat: true }, { defaultPrevented: true }, { ctrlKey: true }]) {
      expect(searchShortcut(event(overrides))).toBe(false);
    }
    expect(searchShortcut(event({ key: 'k', ctrlKey: true, shiftKey: true }))).toBe(false);
  });

  it('ignores single-key slash while typing, but Ctrl/⌘ K works from ordinary fields', () => {
    class FakeElement {
      isContentEditable = false;
      closest() { return this; }
    }
    vi.stubGlobal('HTMLElement', FakeElement);
    try {
      const field = new FakeElement();
      expect(searchShortcut({ key: '/', target: field } as unknown as KeyboardEvent)).toBe(false);
      expect(searchShortcut({ key: 'k', ctrlKey: true, target: field } as unknown as KeyboardEvent)).toBe(true);
      expect(searchShortcut({ key: 'K', metaKey: true, target: field } as unknown as KeyboardEvent)).toBe(true);
    } finally { vi.unstubAllGlobals(); }
  });

  it('shows the header shortcut per platform with a localized Ctrl', () => {
    expect(applePlatform('MacIntel')).toBe(true);
    expect(applePlatform('macOS')).toBe(true);
    expect(applePlatform('iPad')).toBe(true);
    expect(applePlatform('Win32')).toBe(false);
    expect(applePlatform('Linux x86_64')).toBe(false);
    expect(searchShortcutHint(true, 'Strg')).toEqual({ label: '⌘ K', keys: 'Meta+K' });
    expect(searchShortcutHint(false, 'Strg')).toEqual({ label: 'Strg K', keys: 'Control+K' });
  });

  it('uses fixed groups and exact names before prefix/keyword matches', () => {
    expect(searchResults(items, index, 'cafe').map(item => item.id)).toEqual(['p', 'a1', 'a2', 'c']);
  });
  it('supports scoped empty search and explicit inactive inclusion', () => {
    expect(searchResults(items, index, '', 'account').map(item => item.id)).toEqual(['a1', 'a2']);
    expect(searchResults(items, index, 'cafe', 'account', true).map(item => item.id)).toEqual(['a1', 'a2', 'a3']);
  });
  it('suggests pages and commands in global empty state', () => {
    expect(searchResults(items, index, '').map(item => item.id)).toEqual(['p', 'transactions', 'cmd']);
  });
  it('handles accents, punctuation, symbols and fuzzy names without interpreting commands', () => {
    expect(normalizeSearch('  CAFÉ  ')).toBe('cafe');
    expect(searchResults(items, index, 'ACME.B').map(item => item.id)).toEqual(['i']);
    expect(searchResults(items, index, 'ACMB').map(item => item.id)).toEqual(['i']);
    expect(searchResults(items, index, 'Add transacton').map(item => item.id)).toEqual(['cmd']);
    expect(searchResults(items, index, 'Add transaction').map(item => item.id)).toEqual(['cmd']);
    expect(searchResults(items, index, '" OR *')).toEqual([]);
  });
});

describe('shown results with sections ([#19](https://github.com/Rekenraam/rekenraam/issues/19))', () => {
  const alpha = { key: 'institution:1', label: 'Alpha Bank' };
  const beta = { key: 'institution:2', label: 'Beta Bank' };
  const none = { key: 'institution:none', label: 'No institution', last: true };
  const accounts: SearchResult[] = [
    { id: 'plain', group: 'account', title: 'Rainy Reserve', section: none },
    ...[1, 2, 3, 4, 5, 6].map(n => ({ id: `n${n}`, group: 'account' as const, title: `Rainy Reserve ${n}`, section: n % 2 ? alpha : beta }))
  ];
  const accountIndex = createSearchIndex(accounts);
  const ids = (shown: SearchResult[]) => shown.map(item => item.id);

  it('draws a typed exact name first, its section ahead of the alphabetical ones', () => {
    const matches = searchResults(accounts, accountIndex, 'Rainy Reserve', 'account');
    expect(ids(shownResults(matches, 6, { sectioned: true, typed: true })))
      .toEqual(['plain', 'n1', 'n3', 'n5', 'n2', 'n4']);
  });

  it('places each typed section at its best match, keeping rank inside it', () => {
    const ranked: SearchResult[] = [
      { id: 'b1', group: 'account', title: 'b1', section: beta },
      { id: 'a1', group: 'account', title: 'a1', section: alpha },
      { id: 'b2', group: 'account', title: 'b2', section: beta },
      { id: 'n', group: 'account', title: 'n', section: none }
    ];
    expect(ids(shownResults(ranked, 6, { sectioned: true, typed: true }))).toEqual(['b1', 'b2', 'a1', 'n']);
    // The limit applies to the ranking first: a fourth-best match never shows.
    expect(ids(shownResults(ranked, 3, { sectioned: true, typed: true }))).toEqual(['b1', 'b2', 'a1']);
  });

  it('browses whole sections in alphabetical order, no institution last', () => {
    const matches = searchResults(accounts, accountIndex, '', 'account');
    expect(ids(shownResults(matches, 6, { sectioned: true, typed: false })))
      .toEqual(['n1', 'n3', 'n5', 'n2', 'n4', 'n6']);
    expect(ids(shownResults(matches, 10, { sectioned: true, typed: false })).at(-1)).toBe('plain');
  });

  it('leaves unsectioned lists in ranked order, limited per group', () => {
    const matches = searchResults(items, index, 'café', 'all');
    expect(shownResults(matches, 1, { sectioned: false, typed: true }).map(item => item.group))
      .toEqual(['page', 'account', 'category']);
  });
});
