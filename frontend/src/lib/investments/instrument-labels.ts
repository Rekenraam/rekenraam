import type { InvestmentInstrumentResponse } from '#lib/api/investments.ts';
import { distinctOptionLabels, optionLabelIn, optionReading, type OptionIdentity } from '#lib/components/option-labels.ts';
import { m } from '#lib/paraglide/messages.js';

/** What an instrument option needs from the instruments read. */
export type InstrumentOptionSource = Pick<InvestmentInstrumentResponse, 'commodity_id' | 'commodity_code' | 'display_name'> &
  Partial<Pick<InvestmentInstrumentResponse, 'symbol' | 'exchange_code' | 'mic' | 'identifiers'>>;

const instrumentOptionLabels = new WeakMap<readonly InstrumentOptionSource[], Map<number, string>>();

const text = (value: unknown) => (typeof value === 'string' && value.trim() ? value.trim() : undefined);

/** The exchange a listing names: its exchange code, else its MIC. */
const exchangeOf = (item: InstrumentOptionSource) => text(item.exchange_code) ?? text(item.mic);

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
    details: freshDetails([title], [text(item.symbol), exchangeOf(item), text(item.identifiers?.['isin']), item.commodity_code])
  };
}

const tickerOf = (item: InstrumentOptionSource) => item.symbol || item.commodity_code;

/**
 * The label each ticker select has always shown for an instrument no other
 * option resembles, kept exactly ([#140](https://github.com/Rekenraam/rekenraam/issues/140)):
 * `ticker-first` is `VWRL · Global Equity` (payment in lieu), `name-first`
 * is `Global Equity (VWRL)` (transfer in, dividend correction), and
 * `ticker-first-other-name` is the ticker alone when the name is missing or
 * is the ticker (the Returns benchmark). The ticker is the symbol, else the code.
 */
const tickerLabelFormats = {
  'ticker-first': (item: InstrumentOptionSource) => `${tickerOf(item)} · ${item.display_name}`,
  'name-first': (item: InstrumentOptionSource) => `${item.display_name} (${tickerOf(item)})`,
  'ticker-first-other-name': (item: InstrumentOptionSource) =>
    item.display_name && item.display_name !== tickerOf(item) ? `${tickerOf(item)} · ${item.display_name}` : tickerOf(item)
};

export type TickerFormat = keyof typeof tickerLabelFormats;

/**
 * An instrument as an option of a select that always shows its ticker: the
 * select's own label, then what can tell it apart. The ticker and name are
 * already shown, so a detail that repeats them adds nothing.
 */
function tickerIdentity(format: TickerFormat) {
  return (item: InstrumentOptionSource): OptionIdentity => ({
    id: item.commodity_id, title: tickerLabelFormats[format](item),
    details: freshDetails([tickerOf(item), item.display_name].filter(Boolean), [exchangeOf(item), text(item.identifiers?.['isin']), item.commodity_code])
  });
}

const tickerOptionLabels: Record<TickerFormat, WeakMap<readonly InstrumentOptionSource[], Map<number, string>>> = {
  'ticker-first': new WeakMap(), 'name-first': new WeakMap(), 'ticker-first-other-name': new WeakMap()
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
 * name, in the select's own `format`. Two listings of one fund share both
 * name and ticker (a symbol is not unique), so when two options read the
 * same each adds its exchange (code, else MIC), ISIN and code, then its
 * number (bug class 97, [#140](https://github.com/Rekenraam/rekenraam/issues/140)).
 * An instrument no other option resembles keeps the select's own label.
 * `list` is what that select offers; labels are kept per list.
 */
export function instrumentTickerOptionLabel(
  instrument: InstrumentOptionSource,
  list: readonly InstrumentOptionSource[] | undefined,
  format: TickerFormat
): string {
  return optionLabelIn(tickerOptionLabels[format], () => tickerIdentity(format), instrument, list, item => item.commodity_id);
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
