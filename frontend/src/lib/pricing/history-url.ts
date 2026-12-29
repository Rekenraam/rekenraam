import type { ReadonlyURLSearchParams } from '$app/state';

/** What the price history lists. 0 is a side of the pair not chosen yet. */
export type PriceHistorySelection = { base: number; quote: number; includeRetired: boolean };

function commodityID(value: string | null): number {
  const id = Number(value);
  return Number.isSafeInteger(id) && id > 0 ? id : 0;
}

/** The history a link asks for; parameter names are the history API's own. */
export function parsePriceHistorySelection(params: ReadonlyURLSearchParams): PriceHistorySelection {
  return {
    base: commodityID(params.get('base_commodity_id')),
    quote: commodityID(params.get('quote_commodity_id')),
    includeRetired: params.get('include_voided') !== 'false'
  };
}

/** The same page on another selection; every other query parameter stays. */
export function priceHistoryURL(current: Pick<URL, 'href'>, selection: PriceHistorySelection): URL {
  const url = new URL(current.href);
  for (const [name, id] of [['base_commodity_id', selection.base], ['quote_commodity_id', selection.quote]] as const) {
    if (id > 0) url.searchParams.set(name, String(id));
    else url.searchParams.delete(name);
  }
  if (selection.includeRetired) url.searchParams.delete('include_voided');
  else url.searchParams.set('include_voided', 'false');
  return url;
}
