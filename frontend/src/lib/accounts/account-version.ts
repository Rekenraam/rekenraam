import { APIClientError } from '#lib/api/client.ts';
import type { AccountLifecycleRequest, AccountRequest, AccountResponse } from '#lib/api/accounts.ts';
import { saveOutcomeUnknown } from '#lib/api/request-key.ts';

/*
 * An account edit or lifecycle command names the version it was prepared
 * from, and the server refuses it when the account has changed since
 * (https://github.com/Rekenraam/rekenraam/issues/155). The refusal can also
 * come from the browser's own earlier save, whose answer was lost: that is
 * recognised here by what the account now holds, not reported as someone
 * else's change (docs/conventions.md, the whole-record editor rule).
 */

/** What the account editor sends, without the version it was read at. */
export type AccountEdit = Omit<AccountRequest, 'expected_version_id'>;

/** What the server fills in itself for a field the editor left out. */
export type AccountEditReferences = {
  /** Code of a currency by its id; an edit can name a new one by code. */
  currencyCode: (commodityID: number) => string | undefined;
  /** Country of the parent account, or else of the institution. */
  inheritedCountry: (edit: AccountEdit) => string | undefined;
};

export function isAccountVersionStale(error: unknown): boolean {
  return error instanceof APIClientError && error.code === 'ACCOUNT_VERSION_STALE';
}

/**
 * Whether the stored account holds every value an edit asked for. The date and
 * the reason of the save are not values of the account: see `sameEdit`.
 */
export function holdsAccountEdit(stored: AccountResponse, edit: AccountEdit, references: AccountEditReferences): boolean {
  const sameCurrency = edit.default_commodity_code
    ? stored.default_commodity_id !== undefined && references.currencyCode(stored.default_commodity_id) === edit.default_commodity_code
    : stored.default_commodity_id === edit.default_commodity_id;
  return (
    sameCurrency &&
    stored.name === edit.name &&
    stored.account_class === edit.account_class &&
    stored.account_kind === edit.account_kind &&
    stored.allows_postings === edit.allows_postings &&
    stored.parent_account_id === edit.parent_account_id &&
    // A child account takes its parent's institution, whatever the edit says.
    (edit.parent_account_id !== undefined || stored.institution_id === edit.institution_id) &&
    (stored.country_code || undefined) === (edit.country_code ?? (references.inheritedCountry(edit) || undefined)) &&
    (stored.code ?? '') === (edit.code ?? '') &&
    (stored.number_last4 ?? '') === (edit.number_last4 ?? '') &&
    stored.comment_markdown === (edit.comment_markdown ?? '') &&
    // Left out, the server keeps the opened date the account had.
    (edit.opened_on === undefined || stored.opened_on === edit.opened_on)
  );
}

/** The same save sent again: every field, its date and its reason. */
function sameEdit(earlier: AccountEdit, edit: AccountEdit): boolean {
  const fields = new Set([...Object.keys(earlier), ...Object.keys(edit)]) as Set<keyof AccountEdit>;
  return [...fields].every((field) => earlier[field] === edit[field]);
}

/**
 * Whether the stored version carries the date and reason the edit asked for.
 * An earlier-dated correction is never the version in effect today, so it is
 * sent again rather than taken as written.
 */
function recordedAs(stored: AccountResponse, edit: AccountEdit): boolean {
  return (
    (edit.effective_from === undefined || stored.effective_from === edit.effective_from) &&
    (edit.change_reason === undefined || stored.change_reason === edit.change_reason)
  );
}

/**
 * Saves an edit prepared from `base`. `unanswered` lists this form's earlier
 * saves that got no definite answer. Rejects with the server's refusal when
 * the account holds a change that is not one of them.
 */
export async function saveAccountEdit(
  base: AccountResponse,
  edit: AccountEdit,
  unanswered: readonly AccountEdit[],
  io: {
    send: (request: AccountRequest) => Promise<unknown>;
    read: () => Promise<AccountResponse>;
    holds: (stored: AccountResponse, edit: AccountEdit) => boolean;
  }
): Promise<void> {
  try {
    await io.send({ ...edit, expected_version_id: base.version_id });
  } catch (error) {
    if (!isAccountVersionStale(error) || unanswered.length === 0) throw error;
    const stored = await io.read();
    // Only when every unanswered save was this one: with a different one among
    // them, the stored version does not say which was applied.
    if (unanswered.every((earlier) => sameEdit(earlier, edit)) && io.holds(stored, edit) && recordedAs(stored, edit)) return;
    if (!unanswered.some((earlier) => io.holds(stored, earlier))) throw error;
    // The change was this form's own, so going on from it replaces nothing.
    await io.send({ ...edit, expected_version_id: stored.version_id });
  }
}

export type AccountLifecycleAction = 'close' | 'reopen' | 'archive' | 'restore';

const lifecycleStatus = { close: 'closed', reopen: 'active', archive: 'archived', restore: 'closed' } as const;

/**
 * Sends lifecycle commands for the account as the page shows it. One instance
 * per page: it remembers which commands got no definite answer.
 */
export function accountLifecycleCommands(io: {
  send: (action: AccountLifecycleAction, accountID: number, csrfToken: string, request: AccountLifecycleRequest) => Promise<unknown>;
  read: (accountID: number) => Promise<AccountResponse>;
}) {
  const unanswered = new Set<string>();
  return async (account: AccountResponse, action: AccountLifecycleAction, csrfToken: string, date?: string): Promise<void> => {
    const key = `${account.id}:${action}:${date ?? ''}`;
    const dated = date ? (action === 'close' ? { closed_on: date } : { effective_from: date }) : {};
    try {
      await io.send(action, account.id, csrfToken, { ...dated, expected_version_id: account.version_id });
      unanswered.delete(key);
    } catch (error) {
      if (saveOutcomeUnknown(error)) unanswered.add(key);
      if (!isAccountVersionStale(error) || !unanswered.has(key)) throw error;
      const stored = await io.read(account.id);
      unanswered.delete(key);
      const storedDate = action === 'close' ? stored.closed_on : stored.effective_from;
      if (stored.status !== lifecycleStatus[action] || (date && storedDate !== date)) throw error;
    }
  };
}
