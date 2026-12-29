import { APIClientError } from '#lib/api/client.ts';
import type { Instrument } from '#lib/api/instruments.ts';
import { RequestKey } from '#lib/api/request-key.ts';

export type ReplacedID = NonNullable<Instrument['replaced_provider_ids']>[number];

/**
 * The saves of one open instrument editor. Only the answer to a save says
 * which provider IDs it replaced, so a save whose answer was lost is sent
 * again under its request key: the server repeats the first answer.
 *
 * Unlike a create, an edit can follow another one. When the owner changed the
 * form after an unanswered save, that save is settled first and the new one
 * is made after it.
 */
export class InstrumentEdits {
  readonly #key = new RequestKey();
  #replaced: ReplacedID[] = [];

  /** Saves the entry; `replaced` names the IDs of every save it settled. */
  async save(entry: unknown, send: (requestKey: string) => Promise<Instrument>): Promise<{ instrument: Instrument; replaced: ReplacedID[] }> {
    const attempt = async (requestKey: string) => {
      const instrument = await send(requestKey);
      this.#replaced.push(...(instrument.replaced_provider_ids ?? []));
      return instrument;
    };
    // Too old for the server to recognise. Making an edit twice is harmless.
    if (this.#key.expired) this.#key.restart();
    const [earlier] = this.#key.unresolvedEntries();
    if (earlier !== undefined && !this.#key.isUnresolved(entry)) {
      try {
        await this.#key.resend(earlier);
      } catch (error) {
        if (!answered(error)) throw error;
        // The server has no answer to repeat, so nothing is left to recover.
        this.#key.restart();
      }
    }
    let instrument: Instrument;
    try {
      instrument = await this.#key.send(entry, attempt);
    } catch (error) {
      // The save was made and its answer never stored: it is not coming.
      if (!(error instanceof APIClientError) || error.code !== 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE') throw error;
      this.#key.restart();
      instrument = await this.#key.send(entry, attempt);
    }
    const replaced = this.#replaced;
    this.#replaced = [];
    return { instrument, replaced };
  }
}

/** The server looked at the request, so it was not lost or refused at the door. */
function answered(error: unknown): boolean {
  return error instanceof APIClientError && ![0, 401, 403, 429].includes(error.status);
}
