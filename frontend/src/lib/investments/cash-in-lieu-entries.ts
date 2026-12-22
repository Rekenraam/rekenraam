import { RequestKey } from '#lib/api/request-key.ts';
import type { CashInLieuRequest } from '#lib/api/investments.ts';

/** The fields of a cash-in-lieu entry, as the owner typed them. */
export type CashInLieuValues = {
  disposalOn: string;
  paymentOn: string;
  cashAccountID: string;
  currencyID: string;
  quantity: string;
  proceeds: string;
  method: CashInLieuRequest['cost_basis_method'];
  memo: string;
  quantities: Record<string, string | undefined>;
};

/**
 * One split's cash-in-lieu entry (#84). Cash in lieu is recorded from its
 * split, outside New transaction, so no entry context keeps its request key.
 * The page that opens the form keeps this instead: closing and reopening the
 * form finds the key and the fields of a save whose response was lost, and
 * saving again returns the first result. A cancelled entry is not kept.
 */
export class CashInLieuEntry {
  readonly requestKey = new RequestKey();
  #lost: CashInLieuValues | undefined;

  /** Remembers the fields of a failed save, if its outcome is unknown. */
  keep(values: CashInLieuValues): void {
    if (this.requestKey.isUnresolved(values)) this.#lost = values;
  }

  /** The fields to reopen with, while their save's outcome is still unknown. */
  get lost(): CashInLieuValues | undefined {
    return this.#lost && this.requestKey.isUnresolved(this.#lost) ? this.#lost : undefined;
  }
}

/** A page's cash-in-lieu entries, one per split operation. */
export class CashInLieuEntries {
  readonly #entries = new Map<number, CashInLieuEntry>();

  of(splitOperationID: number): CashInLieuEntry {
    let entry = this.#entries.get(splitOperationID);
    if (!entry) {
      entry = new CashInLieuEntry();
      this.#entries.set(splitOperationID, entry);
    }
    return entry;
  }
}
