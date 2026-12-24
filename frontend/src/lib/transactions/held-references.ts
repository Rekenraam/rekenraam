import { m } from '#lib/paraglide/messages.js';
import { resolveAccountLabel, type PostingResponse } from './transaction-labels';

/**
 * The accounts and categories a saved transaction already holds (https://github.com/Rekenraam/rekenraam/issues/83). The
 * editor's pickers list only what a new posting may use: active categories
 * from a capped catalog and active accounts. A category disabled or an
 * account closed or archived after the entry was made is still the posting's
 * account, and the transaction read names it on every posting with its
 * current status, so the editor resolves it from there: no lookup per line,
 * nothing a catalog's size or a late fetch can hide. Bug class 87: an
 * assignment the record already has is kept, never re-checked as a new
 * choice; only the server's dated rules decide whether a save may keep it.
 */
export type HeldAccount = Pick<PostingResponse, 'account_id' | 'account_name' | 'account_code' | 'account_system_role'
  | 'account_builtin_key' | 'account_starter_key' | 'account_currency_code' | 'account_class' | 'account_status'>;

type LoadedEntry = { postings?: readonly HeldAccount[] };

/** Every account the transaction's postings hold, keyed by account ID. */
export function heldAccounts(entries: readonly LoadedEntry[] | undefined): Map<number, HeldAccount> {
  const held = new Map<number, HeldAccount>();
  for (const entry of entries ?? []) {
    for (const posting of entry.postings ?? []) {
      if (!held.has(posting.account_id)) held.set(posting.account_id, posting);
    }
  }
  return held;
}

/**
 * The held account's label with its status when it is no longer active.
 * `takesNoEntries` marks an active one whose Allow postings is off: nothing in
 * its status says so (https://github.com/Rekenraam/rekenraam/issues/79).
 */
export function heldAccountLabel(account: HeldAccount, takesNoEntries = false): string {
  const name = resolveAccountLabel(account);
  switch (account.account_status) {
    case 'archived':
      return m.transactions_reference_archived({ name });
    case 'closed':
      return m.transactions_reference_closed({ name });
    default:
      return takesNoEntries ? m.transactions_reference_no_new_entries({ name }) : name;
  }
}

/** Whether a held account is a category: an income or expense account of the owner's. */
export function isHeldCategory(account: HeldAccount | undefined): boolean {
  return !!account && !account.account_system_role && (account.account_class === 'income' || account.account_class === 'expense');
}

/**
 * The held account when the transaction read says it is closed or archived.
 * That status wins over the editor's catalogs: they are cached and may be
 * older than the transaction just read, and a catalog that still lists the
 * account as active must neither drop its status from the label nor offer it
 * on another line or as a new choice.
 */
export function inactiveHeld(held: ReadonlyMap<number, HeldAccount>, accountID: number): HeldAccount | undefined {
  const account = held.get(accountID);
  return account && account.account_status !== 'active' ? account : undefined;
}

/**
 * Whether the simple or Transfer form can show this account posting: not
 * when the account is held but closed or archived. Their account pickers list
 * active accounts only, so such an entry opens, and stays, in the split
 * editor, where the line shows the account it holds. The initial load and the
 * switch from the split apply this same rule (bug class 79).
 */
export function accountPickerShows(held: ReadonlyMap<number, HeldAccount>, accountID: number): boolean {
  return inactiveHeld(held, accountID) === undefined;
}

/**
 * The account a split line holds that its choices leave out, or undefined:
 * the line shows it as its own option, so the select names what is saved,
 * and no other line or new entry is offered it.
 */
export function heldLineChoice(
  held: ReadonlyMap<number, HeldAccount>,
  choiceIDs: ReadonlySet<number>,
  accountID: string
): HeldAccount | undefined {
  if (accountID === '') return undefined;
  const id = Number(accountID);
  return choiceIDs.has(id) ? undefined : held.get(id);
}
