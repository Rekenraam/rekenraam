import type { InvestmentInstrumentResponse } from '#lib/api/investments.ts';
import { distinctOptionLabels, optionLabelIn, optionReading, type OptionIdentity } from '#lib/components/option-labels.ts';
import { m } from '#lib/paraglide/messages.js';

/** What an instrument option needs from the instruments read. */
export type InstrumentOptionSource = Pick<InvestmentInstrumentResponse, 'commodity_id' | 'commodity_code' | 'display_name'> &
  Partial<Pick<InvestmentInstrumentResponse, 'symbol' | 'exchange_code' | 'identifiers'>>;

const instrumentOptionLabels = new WeakMap<readonly InstrumentOptionSource[], Map<number, string>>();

const text = (value: unknown) => (typeof value === 'string' && value.trim() ? value.trim() : undefined);

/** An instrument as an option: its name, then what can tell it apart. */
function instrumentIdentity(item: InstrumentOptionSource): OptionIdentity {
  const title = text(item.display_name) ?? item.commodity_code;
  // A detail that repeats the name or an earlier detail tells nothing apart.
  const shown = [title];
  const fresh = (value: string | undefined) => {
    if (!value || shown.some(other => optionReading(other) === optionReading(value))) return undefined;
    shown.push(value);
    return value;
  };
  return {
    id: item.commodity_id, title,
    details: [fresh(text(item.symbol)), fresh(text(item.exchange_code)), fresh(text(item.identifiers?.['isin'])), fresh(item.commodity_code)]
  };
}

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
