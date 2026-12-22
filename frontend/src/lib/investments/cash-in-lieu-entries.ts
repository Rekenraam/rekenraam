import { createContext } from 'svelte';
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
 * This does: closing and reopening the form finds the key and the fields of a
 * save whose response was lost, and saving again returns the first result. A
 * cancelled entry is not kept.
 */
export class CashInLieuEntry {
  readonly requestKey = new RequestKey();
  /** The fields of every save whose outcome was unknown, the latest last. */
  #lost: CashInLieuValues[] = [];

  #recordedKey: string | undefined;
  #form: (() => void) | undefined;

  /** The open form's way to close; undefined once none is open. */
  get form(): (() => void) | undefined {
    return this.#form;
  }

  set form(close: (() => void) | undefined) {
    this.#form = close;
  }

  /**
   * Sends a save of these fields, remembered from the start so that a form
   * reopened while it is in flight finds them. False when another attempt
   * already recorded the entry: this answer belongs to no open form.
   */
  async save(values: CashInLieuValues, send: () => Promise<unknown>): Promise<boolean> {
    this.keep(values);
    const key = this.requestKey.value;
    await send();
    if (this.#recordedKey === key) return false;
    this.#recordedKey = key;
    return true;
  }

  /** Remembers the fields of a save; `lost` offers them while it is unanswered. */
  keep(values: CashInLieuValues): void {
    const identity = JSON.stringify(values);
    this.#lost = [...this.#lost.filter((other) => JSON.stringify(other) !== identity), values];
  }

  /**
   * The fields to reopen with: the latest save still without an answer.
   * Settling one save leaves the others to recover.
   */
  get lost(): CashInLieuValues | undefined {
    return this.#lost.findLast((values) => this.requestKey.isUnresolved(values));
  }
}

/** The cash-in-lieu entries, one per split operation. */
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

/**
 * The app shell keeps the entries: a tab, a transaction's detail or a page can
 * unmount while a save is unanswered, and every place that records a split's
 * cash in lieu must find the same key. They end with the signed-in session.
 */
const [getEntries, setEntries] = createContext<CashInLieuEntries>();
export const provideCashInLieuEntries = setEntries;
export const useCashInLieuEntries = getEntries;
