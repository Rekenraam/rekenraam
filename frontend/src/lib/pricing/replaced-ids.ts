// The provider IDs quotes are fetched with, by the code of their source.
const quoteIdentifiers = { coingecko: 'coingecko_id', yahoo_finance: 'yahoo_symbol', twelve_data: 'twelve_data_symbol' } as const;

export type ReplacedID = { sourceCode: string; id: string };

/**
 * The provider IDs a save changed or cleared. An ID entered for the first time
 * replaces none.
 */
export function replacedIDs(before: Record<string, unknown> | undefined, after: Record<string, unknown>): ReplacedID[] {
  return Object.entries(quoteIdentifiers).flatMap(([sourceCode, key]) => {
    const id = String(before?.[key] ?? '').trim();
    return id && id !== String(after[key] ?? '').trim() ? [{ sourceCode, id }] : [];
  });
}
