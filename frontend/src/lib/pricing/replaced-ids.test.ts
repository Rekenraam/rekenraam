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
      { sourceCode: 'coingecko', id: 'bitcoin' },
      { sourceCode: 'yahoo_finance', id: 'BTC-EUR' }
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
});
