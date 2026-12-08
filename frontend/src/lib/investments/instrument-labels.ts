import type { InvestmentInstrumentResponse } from '#lib/api/investments.ts';
import { distinctOptionLabels, optionLabelIn, optionReading, type OptionIdentity } from '#lib/components/option-labels.ts';
import { m } from '#lib/paraglide/messages.js';

/** What an instrument option needs from the instruments read. */
export type InstrumentOptionSource = Pick<InvestmentInstrumentResponse, 'commodity_id' | 'commodity_code' | 'display_name'> &
  Partial<Pick<InvestmentInstrumentResponse, 'symbol' | 'exchange_code' | 'identifiers'>>;

const instrumentOptionLabels = new WeakMap<readonly InstrumentOptionSource[], Map<number, string>>();

const text = (value: unknown) => (typeof value === 'string' && value.trim() ? value.trim() : undefined);

/**
 * `candidates` in order, each left out (undefined) when it repeats text the
 * label already shows or an earlier candidate: it tells nothing apart.
 */
function freshDetails(shown: string[], candidates: readonly (string | undefined)[]): (string | undefined)[] {
  return candidates.map(value => {
    if (!value || shown.some(other => optionReading(other) === optionReading(value))) return undefined;
    shown.push(value);
    return value;
  });
}

/** An instrument as an option: its name, then what can tell it apart. */
function instrumentIdentity(item: InstrumentOptionSource): OptionIdentity {
  const title = text(item.display_name) ?? item.commodity_code;
  return {
    id: item.commodity_id, title,
    details: freshDetails([title], [text(item.symbol), text(item.exchange_code), text(item.identifiers?.['isin']), item.commodity_code])
  };
}

/**
 * Where a ticker select puts the ticker it always shows: before the name
 * (`VWRL · Global Equity`) or after it (`Global Equity (VWRL)`).
 */
export type TickerOrder = 'ticker-first' | 'name-first';

/**
 * An instrument as an option of a select that always shows its ticker (its
 * symbol, else its code) with its name. A name that is missing or reads as
 * the ticker is left out rather than shown twice.
 */
function tickerIdentity(order: TickerOrder) {
  return (item: InstrumentOptionSource): OptionIdentity => {
    const ticker = text(item.symbol) ?? item.commodity_code;
    const name = text(item.display_name);
    const named = name && optionReading(name) !== optionReading(ticker) ? name : undefined;
    const title = !named ? ticker : order === 'ticker-first' ? `${ticker} · ${named}` : `${named} (${ticker})`;
    return {
      id: item.commodity_id, title,
      details: freshDetails(named ? [ticker, named] : [ticker], [text(item.exchange_code), text(item.identifiers?.['isin']), item.commodity_code])
    };
  };
}

const tickerOptionLabels: Record<TickerOrder, WeakMap<readonly InstrumentOptionSource[], Map<number, string>>> = {
  'ticker-first': new WeakMap(), 'name-first': new WeakMap()
};

/**
 * An instrument's label in a list of instruments: its display name, and when
 * another option reads the same (two share classes, two listings), its
 * symbol, exchange, ISIN and code, then its number (bug class 97; display
 * names need not be unique). Every instrument `<option>` names its
 * instrument through this (`option-label-owner.test.ts`). `list` is what
 * that select offers; labels are kept per list.
 */
export function instrumentOptionLabel(instrument: InstrumentOptionSource, list: readonly InstrumentOptionSource[] | undefined): string {
  return optionLabelIn(instrumentOptionLabels, () => instrumentIdentity, instrument, list, item => item.commodity_id);
}

/**
 * An instrument's label in a select that always shows its ticker beside its
 * name, in the select's own `order`. Two listings of one fund share both
 * name and ticker (a symbol is not unique), so when two options read the
 * same each adds its exchange, ISIN and code, then its number (bug class 97,
 * [#140](https://github.com/Rekenraam/rekenraam/issues/140)). An instrument no
 * other option resembles keeps the plain ticker label. `list` is what that
 * select offers; labels are kept per list.
 */
export function instrumentTickerOptionLabel(
  instrument: InstrumentOptionSource,
  list: readonly InstrumentOptionSource[] | undefined,
  order: TickerOrder
): string {
  return optionLabelIn(tickerOptionLabels[order], () => tickerIdentity(order), instrument, list, item => item.commodity_id);
}

/**
 * The option label of the instrument with this commodity ID, held in
 * `instruments`, among `list`; its number when the read does not hold it.
 */
export function instrumentOptionLabelByID(
  instruments: readonly InstrumentOptionSource[] | undefined,
  commodityID: number,
  list: readonly InstrumentOptionSource[] | undefined
): string {
  const instrument = instruments?.find(candidate => candidate.commodity_id === commodityID);
  return instrument ? instrumentOptionLabel(instrument, list) : m.search_object_number({ id: commodityID });
}

/**
 * The instruments behind a list of positions or holdings, in catalog order:
 * the list a position option's instrument is labelled against, so two
 * holdings of same-named instruments read differently (bug class 97). Keep
 * the result in a `$derived` so its labels are worked out once.
 */
export function instrumentsAmong<T extends InstrumentOptionSource>(instruments: readonly T[] | undefined, commodityIDs: Iterable<number>): T[] {
  const wanted = new Set(commodityIDs);
  return (instruments ?? []).filter(instrument => wanted.has(instrument.commodity_id));
}

/**
 * Names for the instruments an action moves between (an exchange's old and
 * new instrument), for its preview and correction header, keyed by commodity
 * ID. Each starts as the label its own picker showed (`shown`: that picker's
 * commodity IDs), so the owner confirms the text they chose. Only labels that
 * still read alike gain what tells them apart, then their numbers (bug class
 * 97). Keep the result in a `$derived`.
 */
export function pickedInstrumentLabels(
  instruments: readonly InstrumentOptionSource[] | undefined,
  picks: readonly { commodityID: number; shown: Iterable<number> }[]
): Map<number, string> {
  return distinctOptionLabels(picks.filter(pick => pick.commodityID > 0).map(({ commodityID, shown }) => {
    const title = instrumentOptionLabelByID(instruments, commodityID, instrumentsAmong(instruments, shown));
    const instrument = instruments?.find(candidate => candidate.commodity_id === commodityID);
    // A detail the picked label already shows as a whole part adds nothing;
    // a ticker that only occurs inside a word of the name (EQ in Equity) does.
    const parts = new Set(title.split(/\s*[()·]\s*/u).map(optionReading).filter(Boolean));
    const details = instrument ? (instrumentIdentity(instrument).details ?? []).filter(detail => !detail || !parts.has(optionReading(detail))) : [];
    return { id: commodityID, title, details };
  }));
}
