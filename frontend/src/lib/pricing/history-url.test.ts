import { describe, expect, it } from 'vitest';
import { parsePriceHistorySelection, priceHistoryURL } from './history-url.ts';

const page = 'https://book.example/app/investments/prices';
const read = (url: URL) => parsePriceHistorySelection(url.searchParams);

describe('price history selection in the URL', () => {
  it('starts with no pair and retired prices listed', () => {
    expect(read(new URL(page))).toEqual({ base: 0, quote: 0, includeRetired: true });
  });

  it('reads back what it writes, half-chosen pairs included', () => {
    for (const selection of [
      { base: 7, quote: 1, includeRetired: false },
      { base: 7, quote: 0, includeRetired: true },
      { base: 0, quote: 1, includeRetired: true }
    ]) expect(read(priceHistoryURL(new URL(page), selection))).toEqual(selection);
  });

  it('keeps other parameters and leaves the given URL alone', () => {
    const current = new URL(`${page}?status=stale&base_commodity_id=7&include_voided=false#history`);
    const next = priceHistoryURL(current, { base: 0, quote: 2, includeRetired: true });
    expect(next.search).toBe('?status=stale&quote_commodity_id=2');
    expect(next.hash).toBe('#history');
    expect(current.searchParams.get('base_commodity_id')).toBe('7');
  });

  it('ignores ids that name nothing', () => {
    for (const id of ['', '0', '-3', '1.5', 'EUR', '9007199254740993'])
      expect(read(new URL(`${page}?base_commodity_id=${id}`)).base).toBe(0);
  });
});
