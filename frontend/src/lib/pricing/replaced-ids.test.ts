import { describe, expect, it } from 'vitest';
import { replacedIDs } from './replaced-ids.ts';

describe('replacedIDs', () => {
  it('names every quote ID a save changed or cleared', () => {
    expect(
      replacedIDs(
        { coingecko_id: 'bitcoin', yahoo_symbol: 'BTC-EUR', twelve_data_symbol: 'BTC' },
        { coingecko_id: 'ethereum', twelve_data_symbol: 'BTC' }
      )
    ).toEqual([
      { identifier: 'coingecko_id', id: 'bitcoin' },
      { identifier: 'yahoo_symbol', id: 'BTC-EUR' }
    ]);
  });

  it('asks nothing for a new instrument, a first ID or an unchanged one', () => {
    expect(replacedIDs(undefined, { coingecko_id: 'bitcoin' })).toEqual([]);
    expect(replacedIDs({}, { coingecko_id: 'bitcoin' })).toEqual([]);
    expect(replacedIDs({ coingecko_id: ' bitcoin ' }, { coingecko_id: 'bitcoin' })).toEqual([]);
  });

  it('ignores identifiers no quote is fetched with', () => {
    expect(replacedIDs({ massive_symbol: 'AAPL', isin: 'US0378331005' }, {})).toEqual([]);
  });

  describe('after a save that got no answer', () => {
    const unanswered = { before: { coingecko_id: 'bitcoin' }, sent: [{ coingecko_id: 'ethereum', yahoo_symbol: '' }] };

    it('names what that save replaced when it was made', () => {
      expect(replacedIDs({ coingecko_id: 'ethereum' }, { coingecko_id: 'ethereum' }, unanswered)).toEqual([{ identifier: 'coingecko_id', id: 'bitcoin' }]);
      expect(replacedIDs({ coingecko_id: 'ethereum' }, { coingecko_id: 'solana' }, unanswered)).toEqual([
        { identifier: 'coingecko_id', id: 'ethereum' },
        { identifier: 'coingecko_id', id: 'bitcoin' }
      ]);
    });

    it('names only what this save replaced when it was not', () => {
      expect(replacedIDs({ coingecko_id: 'litecoin' }, { coingecko_id: 'ethereum' }, unanswered)).toEqual([{ identifier: 'coingecko_id', id: 'litecoin' }]);
    });
  });
});
