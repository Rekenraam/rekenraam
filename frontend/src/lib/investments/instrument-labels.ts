import type { InvestmentInstrumentResponse } from '#lib/api/investments.ts';
import { optionLabelIn, optionReading } from '#lib/components/option-labels.ts';
import { m } from '#lib/paraglide/messages.js';

/** What an instrument option needs from the instruments read. */
export type InstrumentOptionSource = Pick<InvestmentInstrumentResponse, 'commodity_id' | 'commodity_code' | 'display_name'> &
  Partial<Pick<InvestmentInstrumentResponse, 'symbol' | 'exchange_code' | 'identifiers'>>;

const instrumentOptionLabels = new WeakMap<readonly InstrumentOptionSource[], Map<number, string>>();

const text = (value: unknown) => (typeof value === 'string' && value.trim() ? value.trim() : undefined);

/**
 * An instrument's label in a list of instruments: its display name, and when
 * another option reads the same (two share classes, two listings), its
 * symbol, exchange, ISIN and code, then its number (bug class 97; display
 * names need not be unique). Every instrument `<option>` names its
 * instrument through this (`option-label-owner.test.ts`). `list` is what
 * that select offers; labels are kept per list.
 */
export function instrumentOptionLabel(instrument: InstrumentOptionSource, list: readonly InstrumentOptionSource[] | undefined): string {
  return optionLabelIn(instrumentOptionLabels, () => item => {
    const title = text(item.display_name) ?? item.commodity_code;
    const symbol = text(item.symbol);
    // A detail that repeats the name or an earlier detail tells nothing apart.
    const shown = [title];
    const fresh = (value: string | undefined) => {
      if (!value || shown.some(other => optionReading(other) === optionReading(value))) return undefined;
      shown.push(value);
      return value;
    };
    return {
      id: item.commodity_id, title,
      details: [fresh(symbol), fresh(text(item.exchange_code)), fresh(text(item.identifiers?.['isin'])), fresh(item.commodity_code)]
    };
  }, instrument, list, item => item.commodity_id);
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
 * new instrument), for its preview and correction header. Each is labelled
 * among every instrument the action's pickers showed (`shown`: each picker's
 * commodity IDs), so the detail that told a pick apart in its picker stays on
 * it (a detail shown among fewer options is shown among more), and the two
 * never read the same. Keep the result in a `$derived`.
 */
export function pickedInstrumentLabel(
  instruments: readonly InstrumentOptionSource[] | undefined,
  shown: readonly Iterable<number>[]
): (commodityID: number) => string {
  const among = instrumentsAmong(instruments, shown.flatMap(ids => [...ids]));
  return commodityID => instrumentOptionLabelByID(instruments, commodityID, among);
}
