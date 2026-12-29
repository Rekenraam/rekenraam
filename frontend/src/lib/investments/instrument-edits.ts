import type { Instrument } from '#lib/api/instruments.ts';
import { newRequestKey, saveOutcomeUnknown } from '#lib/api/request-key.ts';

export type ReplacedID = NonNullable<Instrument['replaced_provider_ids']>[number];

/** The most keys a save may name (`earlier_request_keys`). */
const maxEarlierKeys = 20;

/**
 * The saves of one open instrument editor. Only the answer to a save says
 * which provider IDs it replaced, so each save has its own request key and
 * names the keys of the earlier ones that got no answer. The server adds what
 * those replaced, if they were made. No earlier save is ever sent again: the
 * owner may have changed the form because it was wrong.
 */
export class InstrumentEdits {
  #unanswered: string[] = [];

  async save(send: (requestKey: string, earlierKeys: string[]) => Promise<Instrument>): Promise<Instrument> {
    const requestKey = newRequestKey();
    try {
      const instrument = await send(requestKey, this.#unanswered);
      this.#unanswered = [];
      return instrument;
    } catch (error) {
      if (saveOutcomeUnknown(error)) this.#unanswered = [...this.#unanswered, requestKey].slice(-maxEarlierKeys);
      throw error;
    }
  }
}
