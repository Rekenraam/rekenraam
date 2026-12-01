import type { ImportResolution, ImportStagedRow } from '#lib/api/imports.ts';
import { parseNormalized } from '#lib/api/imports.ts';
import { PAYEE_SUGGESTION_BATCH_LIMIT, type PayeeSuggestion } from '#lib/api/payees.ts';
import { collapsePayeeName, normalizePayeeName, trimPayeeName } from '#lib/transactions/payee-matching.ts';

/**
 * What import review knows about one name's active-payee matches. Only
 * `ready` is a current answer. A pending or failed lookup may still carry the
 * matches of an earlier answer while it is checked again
 * (PR 112 review: TanStack Query reports success while it refetches).
 */
export type PayeeNameLookup =
  | { status: 'pending' | 'failed'; matches?: PayeeSuggestion[] }
  | { status: 'ready'; matches: PayeeSuggestion[] };

export interface UnknownImportPayeeGroup {
  key: string;
  name: string;
  /** The name to look up: collapsed like the server, but in its own case. */
  lookupName: string;
  rowIDs: number[];
  /**
   * `ready` only while the server's current answer says no active payee has
   * this name; only then may the owner create one.
   */
  status: PayeeNameLookup['status'];
  /**
   * Whether the review can show the group's choices: an answer, current or
   * earlier, says the name needs the owner. A recheck of a name last known to
   * be a payee counts toward the panel's progress but shows no choices.
   */
  answered: boolean;
  /**
   * Some row's spelling is longer than a stored payee name may be, so commit
   * would refuse it as text: the owner must link a payee, even an exact one
   * (PR 112 review), and cannot create one under that spelling.
   */
  nameTooLong: boolean;
  suggestions: PayeeSuggestion[];
}

/** The server's payee name limit, which commit applies to a name kept as text. */
const PAYEE_NAME_MAX_BYTES = 200;
const encoder = new TextEncoder();

const PENDING: PayeeNameLookup = { status: 'pending' };

/**
 * Groups includable staged rows by unresolved payee name.
 *
 * Exact existing payees need no prompt: the shared transaction validation
 * links those during commit. Everything else is shown once per distinct name
 * so a statement containing the same shop twenty times needs one decision.
 *
 * Whether a name is an existing payee comes from `lookup`, the server's check
 * against every active payee (https://github.com/Rekenraam/rekenraam/issues/64).
 * Until that check has answered, a group stays `pending` or `failed`: it may
 * still be an existing payee, so the review must not offer to create it. Only
 * a current answer naming an exact payee drops a group: commit links an exact
 * name on its own, unless the spelling is too long to pass commit's text
 * check, which the owner then resolves by linking. The default lookup answers
 * nothing, which lists every name that needs a check.
 */
export function unknownImportPayeeGroups(
  rows: ImportStagedRow[],
  resolutions: Map<number, ImportResolution>,
  lookup: (key: string) => PayeeNameLookup = () => PENDING
): UnknownImportPayeeGroup[] {
  const groups = new Map<string, { name: string; rowIDs: number[]; nameTooLong: boolean }>();

  for (const row of rows) {
    const resolution = resolutions.get(row.id) ?? {};
    if (
      row.dedupe_status === 'duplicate' ||
      row.dedupe_status === 'excluded' ||
      resolution.exclude ||
      resolution.payee_id !== undefined
    ) {
      continue;
    }

    const name = trimPayeeName(resolution.payee_name || parseNormalized(row).payee_hint);
    const key = normalizePayeeName(name);
    if (key === '') continue;

    const nameTooLong = encoder.encode(name).length > PAYEE_NAME_MAX_BYTES;
    const group = groups.get(key);
    if (group) {
      group.rowIDs.push(row.id);
      group.nameTooLong ||= nameTooLong;
    } else {
      groups.set(key, { name, rowIDs: [row.id], nameTooLong });
    }
  }

  const result: UnknownImportPayeeGroup[] = [];
  for (const [key, group] of groups) {
    const found = lookup(key);
    const exact = found.matches?.some((match) => match.exact) ?? false;
    if (exact && found.status === 'ready' && !group.nameTooLong) continue;
    const answered = found.matches !== undefined && (!exact || group.nameTooLong);
    result.push({
      key,
      ...group,
      lookupName: collapsePayeeName(group.name),
      status: found.status,
      answered,
      suggestions: answered ? (found.matches ?? []) : []
    });
  }
  return result;
}

/**
 * The longest name the batch lookup accepts (the server's
 * payeeLookupNameMaxBytes). A stored payee name is at most 200 bytes, and a
 * name that differs from it only in case is at most three times as long (the
 * one-byte "K" against the three-byte Kelvin sign), so a longer name cannot
 * be an existing payee.
 */
const PAYEE_LOOKUP_NAME_MAX_BYTES = 600;

/**
 * Collects the names asked for in one tick and sends them in batches of at
 * most PAYEE_SUGGESTION_BATCH_LIMIT, so a statement's names cost one request
 * per batch rather than one per name. A failed batch fails each of its names.
 *
 * A name too long to be any stored payee name in another case is answered
 * without a request: the server would refuse it.
 */
export function createPayeeNameBatcher(
  fetchBatch: (names: string[]) => Promise<Map<string, PayeeSuggestion[]>>,
  limit = PAYEE_SUGGESTION_BATCH_LIMIT
) {
  let queued = new Map<string, Promise<PayeeSuggestion[]>>();
  let settle = new Map<string, { resolve: (matches: PayeeSuggestion[]) => void; reject: (error: unknown) => void }>();

  function flush() {
    const waiting = settle;
    queued = new Map();
    settle = new Map();
    const names = [...waiting.keys()];
    for (let start = 0; start < names.length; start += limit) {
      const batch = names.slice(start, start + limit);
      fetchBatch(batch).then(
        (results) => {
          for (const name of batch) {
            const matches = results.get(name);
            if (matches) waiting.get(name)!.resolve(matches);
            else waiting.get(name)!.reject(new Error('payee lookup returned no result for a name'));
          }
        },
        (error: unknown) => {
          for (const name of batch) waiting.get(name)!.reject(error);
        }
      );
    }
  }

  return {
    load(name: string): Promise<PayeeSuggestion[]> {
      if (encoder.encode(name).length > PAYEE_LOOKUP_NAME_MAX_BYTES) return Promise.resolve([]);
      const existing = queued.get(name);
      if (existing) return existing;
      if (settle.size === 0) setTimeout(flush, 0);
      const promise = new Promise<PayeeSuggestion[]>((resolve, reject) => settle.set(name, { resolve, reject }));
      queued.set(name, promise);
      return promise;
    }
  };
}
