import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import {
  normalizePayeeName,
  payeeLookupRequest,
  payeeRequestFields,
  resolvePayeeSave,
  trimPayeeName
} from './payee-matching';

describe('normalizePayeeName', () => {
  it('matches how payee records are stored: trimmed, collapsed, lowercased', () => {
    expect(normalizePayeeName('  Market   Hall ')).toBe('market hall');
  });

  // The server's own vectors (TestPayeeNameNormalizationVectors): the editor
  // decides a repeat of the recorded name by this comparison, so it must
  // agree with the server's exactly, whatever the browser's locale.
  const vectors: Array<{ name: string; input: string; normalized: string; trimmed: string }> = JSON.parse(readFileSync(
    new URL('../../../../backend/internal/app/testdata/payee_name_normalization.json', import.meta.url), 'utf8'));

  it.each(vectors)('agrees with the server: $name', ({ input, normalized, trimmed }) => {
    expect(normalizePayeeName(input)).toBe(normalized);
    expect(trimPayeeName(input)).toBe(trimmed);
  });
});

describe('transaction editor payee lookup', () => {
  const openingName = 'Old unlinked payee';

  it('keeps a save available for an untouched unlinked name', () => {
    const request = payeeLookupRequest(openingName, openingName, 'untouched');
    expect(request.term).toBe('');
    expect(resolvePayeeSave(request, 'pending', undefined).kind).toBe('save');
  });

  it.each(['focused', 'typed'] as const)('looks up the opening name when %s without gating the save', (interaction) => {
    const request = payeeLookupRequest(` ${openingName} `, openingName, interaction);
    expect(request.term).toBe(openingName);
    expect(resolvePayeeSave(request, 'pending', undefined).kind).toBe('save');
    expect(resolvePayeeSave(request, 'failed', undefined).kind).toBe('save');
    expect(resolvePayeeSave(request, 'ready', undefined).kind).toBe('save');
  });

  it('lets the owner clear the payee without a lookup', () => {
    const request = payeeLookupRequest(' ', openingName, 'typed');
    expect(request.term).toBe('');
    expect(resolvePayeeSave(request, 'pending', undefined).kind).toBe('save');
  });

  it('requires a successful lookup before linking or confirming a changed name', () => {
    const request = payeeLookupRequest('New payee', openingName, 'typed');
    expect(request.term).toBe('New payee');
    const exact = { id: 5, name: 'New payee', exact: true };
    expect(resolvePayeeSave(request, 'pending', undefined).kind).toBe('block');
    expect(resolvePayeeSave(request, 'failed', undefined).kind).toBe('block');
    expect(resolvePayeeSave(request, 'ready', undefined).kind).toBe('confirm');
    expect(resolvePayeeSave(request, 'ready', exact)).toEqual({ kind: 'link', payee: exact });
  });
});

// PR #111 review: the editor itself must not pick a payee the owner did not
// choose. The server keeps a link on a normalized repeat of the recorded
// name, and only an explicit null unlinks.
describe('transaction editor payee save without a chosen payee', () => {
  const exact = { id: 9, name: 'Fish Market', exact: true };

  it('leaves a normalized repeat of the opening name to the server', () => {
    const request = payeeLookupRequest('  fish   MARKET ', 'Fish Market', 'typed');
    expect(request.term).toBe('fish   MARKET');
    expect(resolvePayeeSave(request, 'ready', exact).kind).toBe('save');
  });

  it('keeps an explicit unlink through a changed name until a payee is chosen', () => {
    const request = payeeLookupRequest('Fish Market', 'Old shop', 'typed', true);
    expect(request.term).toBe('Fish Market');
    expect(resolvePayeeSave(request, 'pending', undefined).kind).toBe('save');
    expect(resolvePayeeSave(request, 'ready', exact).kind).toBe('save');
  });
});

describe('payeeRequestFields', () => {
  const linked = { id: 4, name: 'Fish Market' };
  const freeText = { id: null, name: 'Fish Market' };

  it('sends a chosen or kept payee by id', () => {
    expect(payeeRequestFields({ payeeID: 4, name: 'Fish Market', unlinked: false, saved: linked })).toEqual({ payee_id: 4 });
    expect(payeeRequestFields({ payeeID: 7, name: 'Other', unlinked: false })).toEqual({ payee_id: 7 });
  });

  it('sends only the name on a new entry, whatever was unlinked', () => {
    expect(payeeRequestFields({ name: ' Fish Market ', unlinked: true })).toEqual({ payee_name: 'Fish Market' });
    expect(payeeRequestFields({ name: '', unlinked: false })).toEqual({});
  });

  it('sends explicit null with the name after an unlink', () => {
    expect(payeeRequestFields({ name: 'Fish Market', unlinked: true, saved: linked })).toEqual({ payee_id: null, payee_name: 'Fish Market' });
    expect(payeeRequestFields({ name: '', unlinked: true, saved: linked })).toEqual({ payee_id: null });
  });

  it('leaves a repeat of a linked name to the server, which keeps the link', () => {
    expect(payeeRequestFields({ name: 'fish market', unlinked: false, saved: linked })).toEqual({ payee_name: 'fish market' });
  });

  it('keeps stored free text unlinked when the name is unchanged', () => {
    expect(payeeRequestFields({ name: 'Fish Market', unlinked: false, saved: freeText })).toEqual({ payee_id: null, payee_name: 'Fish Market' });
    expect(payeeRequestFields({ name: ' fish  market', unlinked: false, saved: freeText })).toEqual({ payee_id: null, payee_name: 'fish  market' });
  });

  it('lets a changed name on a free-text transaction match as before', () => {
    expect(payeeRequestFields({ name: 'Corner Bakery', unlinked: false, saved: freeText })).toEqual({ payee_name: 'Corner Bakery' });
  });

  it('clears the payee when the field is emptied without an unlink', () => {
    expect(payeeRequestFields({ name: ' ', unlinked: false, saved: linked })).toEqual({});
    expect(payeeRequestFields({ name: '', unlinked: false, saved: freeText })).toEqual({});
  });
});

describe('transaction editor payee repeat across Unicode case', () => {
  it('treats a lowercase retype of a dotted capital I as a repeat, not a new name', () => {
    const request = payeeLookupRequest('istanbul shop', 'İstanbul Shop', 'typed');
    expect(resolvePayeeSave(request, 'ready', { id: 3, name: 'istanbul shop', exact: true }).kind).toBe('save');
  });
});

// PR #111 review: String.prototype.trim strips U+FEFF, which the server keeps,
// so a retyped "kiosk\uFEFF" looked up and saved as "kiosk".
describe('transaction editor payee repeat with a trailing byte-order mark', () => {
  it('keeps U+FEFF in the lookup term and treats the retype as a repeat', () => {
    const request = payeeLookupRequest('kiosk\uFEFF', 'Kiosk\uFEFF', 'typed');
    expect(request.term).toBe('kiosk\uFEFF');
    expect(resolvePayeeSave(request, 'ready', { id: 3, name: 'Kiosk', exact: true }).kind).toBe('save');
  });

  it('keeps U+FEFF in the saved name', () => {
    expect(payeeRequestFields({ name: ' kiosk\uFEFF ', unlinked: false, saved: { id: 4, name: 'Kiosk\uFEFF' } }))
      .toEqual({ payee_name: 'kiosk\uFEFF' });
  });
});

// PR #111 review: an edge regex retried the trailing match from every space
// in an interior run, so trimming grew quadratically (about 14 s here at
// 100,000 spaces) and stalled the editor and import preview.
describe('payee name trimming cost', () => {
  it('stays linear in a long run of interior spaces', () => {
    const value = `\u0085 a${' '.repeat(100_000)}b ﻿`;
    const started = performance.now();
    expect(trimPayeeName(value)).toBe(`a${' '.repeat(100_000)}b ﻿`);
    expect(normalizePayeeName(value)).toBe('a b ﻿');
    expect(performance.now() - started).toBeLessThan(1000);
  });
});
