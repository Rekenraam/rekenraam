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

export type CashInLieuEntryForm = {
  /** The fields it shows. */
  values: () => CashInLieuValues;
  /** They are saved. */
  close: () => void;
  /**
   * The payment it was opened on is saved, but it shows other values. They may
   * be meant as its correction, and would now be recorded as a second payment.
   */
  superseded: () => void;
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

  /** The form open on this entry, if any. */
  form: CashInLieuEntryForm | undefined;

  /**
   * Sends a save of these fields, remembered from the start so that a form
   * reopened while it is in flight finds them. Returns the form to close: the
   * one still showing the payment this answer recorded. None when another
   * attempt recorded it first, or when the open form was changed since: that
   * form is told at once, before its next save could use the new key.
   */
  async save(values: CashInLieuValues, send: (onRecorded: () => void) => Promise<unknown>): Promise<CashInLieuEntryForm | undefined> {
    this.keep(values);
    let completed: CashInLieuEntryForm | undefined;
    await send(() => {
      if (!this.form) return;
      if (JSON.stringify(this.form.values()) === JSON.stringify(values)) completed = this.form;
      else this.form.superseded();
    });
    return completed;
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
