import type { ImportResolution, ImportStagedRow } from '#lib/api/imports.ts';
import { parseNormalized } from '#lib/api/imports.ts';
import { PAYEE_SUGGESTION_BATCH_LIMIT, type PayeeSuggestion } from '#lib/api/payees.ts';
import { normalizePayeeName, trimPayeeName } from '#lib/transactions/payee-matching.ts';

/** What import review knows about one name's active-payee matches. */
export type PayeeNameLookup =
  | { status: 'pending' | 'failed' }
  | { status: 'ready'; matches: PayeeSuggestion[] };

export interface UnknownImportPayeeGroup {
  key: string;
  name: string;
  rowIDs: number[];
  /** `ready` only once the server has checked the name against every active payee. */
  status: PayeeNameLookup['status'];
  suggestions: PayeeSuggestion[];
}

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
 * still be an existing payee, so the review must not offer to create it. The
 * default lookup answers nothing, which lists every name that needs a check.
 */
export function unknownImportPayeeGroups(
  rows: ImportStagedRow[],
  resolutions: Map<number, ImportResolution>,
  lookup: (key: string) => PayeeNameLookup = () => PENDING
): UnknownImportPayeeGroup[] {
  const groups = new Map<string, { name: string; rowIDs: number[] }>();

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

    const group = groups.get(key);
    if (group) {
      group.rowIDs.push(row.id);
    } else {
      groups.set(key, { name, rowIDs: [row.id] });
    }
  }

  const result: UnknownImportPayeeGroup[] = [];
  for (const [key, group] of groups) {
    const found = lookup(key);
    if (found.status !== 'ready') {
      result.push({ key, ...group, status: found.status, suggestions: [] });
    } else if (!found.matches.some((match) => match.exact)) {
      result.push({ key, ...group, status: 'ready', suggestions: found.matches });
    }
  }
  return result;
}

/** Payee names are at most 200 bytes; the lookup refuses a longer query. */
const PAYEE_NAME_MAX_BYTES = 200;

/**
 * Collects the names asked for in one tick and sends them in batches of at
 * most PAYEE_SUGGESTION_BATCH_LIMIT, so a statement's names cost one request
 * per batch rather than one per name. A failed batch fails each of its names.
 *
 * A name longer than any payee name can be is answered without a request: it
 * cannot equal a stored payee, and the server would refuse it.
 */
export function createPayeeNameBatcher(
  fetchBatch: (names: string[]) => Promise<Map<string, PayeeSuggestion[]>>,
  limit = PAYEE_SUGGESTION_BATCH_LIMIT
) {
  let queued = new Map<string, Promise<PayeeSuggestion[]>>();
  let settle = new Map<string, { resolve: (matches: PayeeSuggestion[]) => void; reject: (error: unknown) => void }>();
  const encoder = new TextEncoder();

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
      if (encoder.encode(name).length > PAYEE_NAME_MAX_BYTES) return Promise.resolve([]);
      const existing = queued.get(name);
      if (existing) return existing;
      if (settle.size === 0) setTimeout(flush, 0);
      const promise = new Promise<PayeeSuggestion[]>((resolve, reject) => settle.set(name, { resolve, reject }));
      queued.set(name, promise);
      return promise;
    }
  };
}
