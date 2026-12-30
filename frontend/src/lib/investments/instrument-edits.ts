import { createContext } from 'svelte';
import type { Instrument } from '#lib/api/instruments.ts';
import { newRequestKey, saveOutcomeUnknown } from '#lib/api/request-key.ts';

export type ReplacedID = NonNullable<Instrument['replaced_provider_ids']>[number];

/** The most keys a save may name (`earlier_request_keys`). */
const maxEarlierKeys = 20;

/**
 * The instrument saves that have no answer yet. Only the answer to a save says
 * which provider IDs it replaced, so each save has its own request key and
 * names the keys of the instrument's earlier ones without an answer. The
 * server adds what those replaced, if they were made, and refuses one that
 * arrives later. No earlier save is ever sent again: the owner may have
 * changed the form because it was wrong.
 */
export class InstrumentEdits {
  readonly #unanswered = new Map<number, string[]>();

  async save(instrumentID: number, send: (requestKey: string, earlierKeys: string[]) => Promise<Instrument>): Promise<Instrument> {
    const requestKey = newRequestKey();
    const earlier = this.#of(instrumentID).slice(-maxEarlierKeys);
    // From here on: the page can be left and opened again before the answer.
    this.#unanswered.set(instrumentID, [...this.#of(instrumentID), requestKey]);
    try {
      const instrument = await send(requestKey, earlier);
      this.#settle(instrumentID, [...earlier, requestKey]);
      return instrument;
    } catch (error) {
      if (!saveOutcomeUnknown(error)) this.#settle(instrumentID, [requestKey]);
      throw error;
    }
  }

  #of(instrumentID: number) {
    return this.#unanswered.get(instrumentID) ?? [];
  }
  #settle(instrumentID: number, keys: string[]) {
    this.#unanswered.set(instrumentID, this.#of(instrumentID).filter((key) => !keys.includes(key)));
  }
}

/**
 * The app shell keeps them: the owner can open another instrument or leave the
 * page while a save has no answer. They end with the signed-in session.
 */
const [getEdits, setEdits] = createContext<InstrumentEdits>();
export const provideInstrumentEdits = setEdits;
export const useInstrumentEdits = getEdits;
