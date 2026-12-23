import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ImportResolution, ImportStagedRow } from '#lib/api/imports.ts';
import type { PayeeSuggestion } from '#lib/api/payees.ts';
import { normalizePayeeName } from '#lib/transactions/payee-matching.ts';
import {
  canCreatePayeeNamed,
  createPayeeNameBatcher,
  keepsAsPayeeText,
  unknownImportPayeeGroups,
  type PayeeNameLookup
} from './payee-resolution';

const suggestion = (id: number, name: string, exact = false): PayeeSuggestion => ({ id, name, exact });

/** The server's answer for a book whose payees are `names`. */
function serverLookup(names: Record<number, string>, near: Record<string, PayeeSuggestion[]> = {}) {
  return (key: string): PayeeNameLookup => {
    const exact = Object.entries(names).find(([, name]) => normalizePayeeName(name) === key);
    return {
      status: 'ready',
      matches: exact ? [suggestion(Number(exact[0]), exact[1], true)] : (near[key] ?? [])
    };
  };
}

function row(
  id: number,
  payeeHint: string,
  dedupeStatus: ImportStagedRow['dedupe_status'] = 'new'
): ImportStagedRow {
  return {
    id,
    batch_id: 1,
    row_index: id - 1,
    dedupe_fingerprint: `row-${id}`,
    source_changed: false,
    source_charges_changed: false,
    source_charges: null,
    source_buy_operation: false,
    source_sale_operation: false,
    normalized: JSON.stringify({
      date: '2026-08-28',
      amount: '-12.34',
      commodity_hint: 'EUR',
      payee_hint: payeeHint,
      category_hint: '',
      account_hint: '',
      transfer_hint: '',
      memo: '',
      external_ref: '',
      splits: []
    }),
    raw: '{}',
    dedupe_status: dedupeStatus,
    resolution: '{}',
    commit_status: 'pending',
    commit_effects: []
  };
}

describe('unknownImportPayeeGroups', () => {
  const book = serverLookup({ 1: 'Market Hall', 2: 'Corner Bakery' });

  it('groups repeated unknown names using the same normalization as stored payees', () => {
    const groups = unknownImportPayeeGroups(
      [row(1, 'Coffee Place'), row(2, '  coffee   place '), row(3, 'Another Shop')],
      new Map(),
      book
    );

    expect(groups.map((group) => ({ name: group.name, rowIDs: group.rowIDs, status: group.status }))).toEqual([
      { name: 'Coffee Place', rowIDs: [1, 2], status: 'ready' },
      { name: 'Another Shop', rowIDs: [3], status: 'ready' }
    ]);
  });

  it('does not ask about exact existing, already resolved, duplicate, excluded, or blank payees', () => {
    const resolutions = new Map<number, ImportResolution>([
      [2, { payee_id: 1, payee_name: 'Market Hall' }],
      [4, { exclude: true }]
    ]);

    const groups = unknownImportPayeeGroups(
      [
        row(1, ' market hall '),
        row(2, 'Unresolved text'),
        row(3, 'Duplicate text', 'duplicate'),
        row(4, 'Excluded locally'),
        row(5, '', 'new'),
        row(6, 'Excluded on server', 'excluded')
      ],
      resolutions,
      book
    );

    expect(groups).toEqual([]);
  });

  // https://github.com/Rekenraam/rekenraam/issues/64: the server checks the
  // name against every payee, so Vendor 2000 is known although the
  // payee list stops at Vendor 1999.
  it('asks nothing about a payee the server knows beyond the old list limit', () => {
    const lookup = vi.fn(serverLookup({ 2001: 'Vendor 2000' }));
    expect(unknownImportPayeeGroups([row(1, 'VENDOR  2000')], new Map(), lookup)).toEqual([]);
    expect(lookup).toHaveBeenCalledWith('vendor 2000');
  });

  it('offers the server\'s near matches for each unknown name', () => {
    const near = [suggestion(2001, 'Vendor 2000')];
    const [group] = unknownImportPayeeGroups([row(1, 'Vendr 2000')], new Map(), serverLookup({}, { 'vendr 2000': near }));

    expect(group).toMatchObject({ name: 'Vendr 2000', status: 'ready', suggestions: near });
  });

  it('keeps an unchecked or failed name out of the create flow', () => {
    const lookup = (key: string): PayeeNameLookup => (key === 'market hall' ? { status: 'failed' } : { status: 'pending' });
    const groups = unknownImportPayeeGroups([row(1, 'Market Hall'), row(2, 'Coffee Place')], new Map(), lookup);

    expect(groups.map((group) => ({ name: group.name, status: group.status, suggestions: group.suggestions }))).toEqual([
      { name: 'Market Hall', status: 'failed', suggestions: [] },
      { name: 'Coffee Place', status: 'pending', suggestions: [] }
    ]);
  });

  // PR 112 review: a refetch still reports success with the last answer, so
  // a name being checked again must not offer Create.
  it('keeps an earlier answer on screen but out of the create flow while it is checked again', () => {
    const near = [suggestion(1, 'Market Hall')];
    const refreshing = (key: string): PayeeNameLookup =>
      key === 'markt hall' ? { status: 'pending', matches: near } : { status: 'failed', matches: [suggestion(2, 'Corner Bakery', true)] };
    const groups = unknownImportPayeeGroups([row(1, 'Markt Hall'), row(2, 'corner bakery')], new Map(), refreshing);

    expect(groups).toEqual([
      { key: 'markt hall', name: 'Markt Hall', lookupName: 'Markt Hall', rowIDs: [1], status: 'pending', answered: true, needsPayeeID: false, createName: 'Markt Hall', suggestions: near },
      // Last known as a payee, but its recheck failed: it counts toward the
      // panel's failure (with Retry) and shows no choices (PR 112 review).
      { key: 'corner bakery', name: 'corner bakery', lookupName: 'corner bakery', rowIDs: [2], status: 'failed', answered: false, needsPayeeID: false, createName: 'corner bakery', suggestions: [] }
    ]);
  });

  it('drops an exact payee only on a current answer', () => {
    const exact = [suggestion(2, 'Corner Bakery', true)];
    for (const status of ['pending', 'failed'] as const) {
      const [group] = unknownImportPayeeGroups([row(1, 'Corner Bakery')], new Map(), () => ({ status, matches: exact }));
      expect(group).toMatchObject({ status, answered: false, suggestions: [] });
    }
    expect(unknownImportPayeeGroups([row(1, 'Corner Bakery')], new Map(), () => ({ status: 'ready', matches: exact }))).toEqual([]);
  });

  // PR 112 review: 90 Kelvin signs (270 bytes) name the stored "k" x 90, but
  // commit refuses a 270-byte spelling as text. The owner links the payee.
  it('offers an exact payee for linking when the spelling is too long to keep as text', () => {
    const kelvin = '\u212a'.repeat(90);
    const stored = suggestion(7, 'k'.repeat(90), true);
    const [group] = unknownImportPayeeGroups([row(1, kelvin)], new Map(), () => ({ status: 'ready', matches: [stored] }));

    expect(group).toMatchObject({ name: kelvin, status: 'ready', answered: true, needsPayeeID: true, createName: undefined, suggestions: [stored] });
    const [fits] = unknownImportPayeeGroups([row(1, '\u212a'.repeat(66))], new Map(), () => ({ status: 'ready', matches: [stored] }));
    expect(fits).toBeUndefined();
  });

  // PR 112 review: lowercasing "Ⱥ" (two bytes) gives "ⱥ" (three), so the
  // lookup sends the name in its own case and lets the server normalize it.
  it('looks a name up in its own case, collapsed like the server', () => {
    const [spaced, growing] = unknownImportPayeeGroups(
      [row(1, '  Vendor \u00a0  2000 '), row(2, 'Ⱥ'.repeat(67))],
      new Map()
    );
    expect(spaced).toMatchObject({ key: 'vendor 2000', lookupName: 'Vendor 2000', answered: false });
    expect(growing).toMatchObject({ key: 'ⱥ'.repeat(67), lookupName: 'Ⱥ'.repeat(67) });
  });

  // PR 112 review: commit checks the spelling as written, the payee API checks
  // it collapsed, so internal padding or a tab fails the first, not the second.
  // The Go side reads the same vectors (TestPayeeTextCheckVectors).
  it('tells a spelling commit keeps as text from a name a payee can take, as the server does', () => {
    const vectors: Array<{ name: string; input: string; keeps_as_text: boolean; creatable: boolean }> = JSON.parse(readFileSync(
      new URL('../../../../backend/internal/app/testdata/payee_text_checks.json', import.meta.url), 'utf8'));
    expect(vectors.length).toBeGreaterThan(0);
    for (const vector of vectors) {
      expect([keepsAsPayeeText(vector.input), canCreatePayeeNamed(vector.input)], vector.name)
        .toEqual([vector.keeps_as_text, vector.creatable]);
    }
  });

  it('asks for a payee when a spelling fails commit, and offers Create when the payee API accepts the name', () => {
    const padded = `New padded${' '.repeat(205)}shop`;
    const [fresh] = unknownImportPayeeGroups([row(1, padded)], new Map(), () => ({ status: 'ready', matches: [] }));
    expect(fresh).toMatchObject({ key: 'new padded shop', needsPayeeID: true, createName: 'New padded shop', suggestions: [] });

    const zebra = suggestion(2001, 'Zebra Market', true);
    const [tabbed] = unknownImportPayeeGroups([row(2, 'Zebra\tMarket')], new Map(), () => ({ status: 'ready', matches: [zebra] }));
    // A current exact answer offers the link and no Create, which would only
    // conflict with the existing payee (PR 112 review).
    expect(tabbed).toMatchObject({ key: 'zebra market', needsPayeeID: true, createName: undefined, suggestions: [zebra] });
  });

  // PR 112 review: the first row's spelling (270 bytes of Kelvin signs) cannot
  // be a payee name, but the second row's "k" x 90 can; the group creates that.
  it('creates a payee under the first spelling in the group the payee API accepts', () => {
    const rows = [row(1, '\u212a'.repeat(90)), row(2, 'k'.repeat(90))];
    const [group] = unknownImportPayeeGroups(rows, new Map(), () => ({ status: 'ready', matches: [] }));
    expect(group).toMatchObject({ name: '\u212a'.repeat(90), rowIDs: [1, 2], needsPayeeID: true, createName: 'k'.repeat(90) });

    const [alone] = unknownImportPayeeGroups([rows[0]], new Map(), () => ({ status: 'ready', matches: [] }));
    expect(alone.createName).toBeUndefined();
  });

  it('lists every name that needs a check when no lookup is given', () => {
    const groups = unknownImportPayeeGroups([row(1, 'Market Hall'), row(2, 'market hall'), row(3, 'Coffee Place')], new Map());
    expect(groups.map((group) => [group.key, group.status])).toEqual([
      ['market hall', 'pending'],
      ['coffee place', 'pending']
    ]);
  });

  // PR #111 review: trim() stripped U+FEFF, so "Kiosk\uFEFF" matched an
  // existing "Kiosk" and was never asked about; the server treats them apart.
  it('asks about a name the server tells apart by a trailing byte-order mark', () => {
    const groups = unknownImportPayeeGroups([row(1, 'Kiosk\uFEFF')], new Map(), serverLookup({ 3: 'Kiosk' }));
    expect(groups.map((group) => ({ key: group.key, name: group.name, rowIDs: group.rowIDs }))).toEqual([
      { key: 'kiosk\uFEFF', name: 'Kiosk\uFEFF', rowIDs: [1] }
    ]);
  });
});

describe('createPayeeNameBatcher', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const answer = (names: string[]) => new Map(names.map((name) => [name, [suggestion(1, name, true)]]));

  it('sends the names asked for in one tick as one request', async () => {
    const fetchBatch = vi.fn(async (names: string[]) => answer(names));
    const batcher = createPayeeNameBatcher(fetchBatch);

    const results = Promise.all([batcher.load('a'), batcher.load('b'), batcher.load('a')]);
    await vi.runAllTimersAsync();

    expect(fetchBatch).toHaveBeenCalledTimes(1);
    expect(fetchBatch).toHaveBeenCalledWith(['a', 'b']);
    expect((await results).map((matches) => matches[0].name)).toEqual(['a', 'b', 'a']);
  });

  it('splits a long statement into batches of the server limit', async () => {
    const fetchBatch = vi.fn(async (names: string[]) => answer(names));
    const batcher = createPayeeNameBatcher(fetchBatch, 2);

    const results = Promise.all(['a', 'b', 'c', 'd', 'e'].map((name) => batcher.load(name)));
    await vi.runAllTimersAsync();
    await results;

    expect(fetchBatch.mock.calls.map(([names]) => names)).toEqual([['a', 'b'], ['c', 'd'], ['e']]);
  });

  it('fails only the names of a failed batch, and asks again on retry', async () => {
    const fetchBatch = vi.fn(async (names: string[]) => {
      if (names.includes('a')) throw new Error('offline');
      return answer(names);
    });
    const batcher = createPayeeNameBatcher(fetchBatch, 1);

    const first = batcher.load('a');
    const second = batcher.load('b');
    const firstSettled = expect(first).rejects.toThrow('offline');
    await vi.runAllTimersAsync();
    await firstSettled;
    await expect(second).resolves.toEqual([suggestion(1, 'b', true)]);

    fetchBatch.mockImplementation(async (names: string[]) => answer(names));
    const retry = batcher.load('a');
    await vi.runAllTimersAsync();
    await expect(retry).resolves.toEqual([suggestion(1, 'a', true)]);
    expect(fetchBatch).toHaveBeenCalledTimes(3);
  });

  it('fails a name the response leaves out instead of calling it unknown', async () => {
    const batcher = createPayeeNameBatcher(async () => new Map());
    const result = batcher.load('a');
    const settled = expect(result).rejects.toThrow();
    await vi.runAllTimersAsync();
    await settled;
  });

  // A stored name is at most 200 bytes; the three-byte Kelvin sign
  // lowercases to the one-byte "k", so 600 bytes can still be an exact match.
  it('asks about a name up to three times a payee name and answers a longer one without a request', async () => {
    const fetchBatch = vi.fn(async (names: string[]) => answer(names));
    const batcher = createPayeeNameBatcher(fetchBatch);

    const longest = '\u212a'.repeat(200);
    const asked = batcher.load(longest);
    await expect(batcher.load('\u212a'.repeat(201))).resolves.toEqual([]);
    await vi.runAllTimersAsync();
    await expect(asked).resolves.toEqual([suggestion(1, longest, true)]);
    expect(fetchBatch).toHaveBeenCalledWith([longest]);
  });
});
