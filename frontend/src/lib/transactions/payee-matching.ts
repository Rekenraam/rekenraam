/**
 * Matching a typed payee name against existing payee records.
 *
 * T-50: a typed name that names no payee used to be stored as free text, and
 * every such transaction collapsed into one "no payee recorded" row in the
 * spending report. The backend now links an *exact* match on its own; this
 * editor and import review use the matches to decide when to ask the owner.
 */

import MiniSearch from 'minisearch';
import type { PayeeResponse, PayeeSuggestion } from '#lib/api/payees.ts';

export type PayeeInteraction = 'untouched' | 'focused' | 'typed';

/**
 * The lookup a typed payee name needs before saving. A save waits for it only
 * when the name is new: a repeat of the opening name (normalized, as the
 * server compares it) keeps what the transaction has, so the editor must not
 * link an active namesake on its own
 * (https://github.com/Rekenraam/rekenraam/issues/66). After an explicit unlink
 * the name saves as text until the owner picks a payee from the suggestions.
 */
export function payeeLookupRequest(name: string, openingName: string, interaction: PayeeInteraction, unlinked = false) {
  const term = interaction === 'untouched' ? '' : name.trim();
  return {
    term,
    requiredForSave: !unlinked && interaction === 'typed' && term !== '' &&
      normalizePayeeName(term) !== normalizePayeeName(openingName)
  };
}

type PayeeRequestFields = { payee_id?: number | null; payee_name?: string };

/**
 * The payee fields of a transaction request. `saved` is the edited
 * transaction's stored payee; a new entry or a correction has none to keep or
 * drop. On an edit, explicit null keeps the name as text
 * (https://github.com/Rekenraam/rekenraam/issues/66): after an
 * unlink, and for stored free text whose name is unchanged, which the server
 * would otherwise match to an active namesake. A repeat of a linked name is
 * sent as a name, and the server keeps the link.
 */
export function payeeRequestFields(input: {
  payeeID?: number;
  name: string;
  unlinked: boolean;
  saved?: { id?: number | null; name?: string | null };
}): PayeeRequestFields {
  if (input.payeeID !== undefined) return { payee_id: input.payeeID };
  const name = input.name.trim();
  const fields: PayeeRequestFields = name ? { payee_name: name } : {};
  const saved = input.saved;
  if (!saved) return fields;
  const keepsFreeText = saved.id == null && name !== '' &&
    normalizePayeeName(name) === normalizePayeeName(saved.name ?? '');
  return input.unlinked || keepsFreeText ? { payee_id: null, ...fields } : fields;
}

type PayeeSaveDecision =
  | { kind: 'save' | 'block' | 'confirm' }
  | { kind: 'link'; payee: PayeeSuggestion };

export function resolvePayeeSave(
  request: ReturnType<typeof payeeLookupRequest>,
  status: 'pending' | 'failed' | 'ready',
  exact: PayeeSuggestion | undefined
): PayeeSaveDecision {
  if (!request.requiredForSave) return { kind: 'save' };
  if (status !== 'ready') return { kind: 'block' };
  return exact ? { kind: 'link', payee: exact } : { kind: 'confirm' };
}

/** The same normalization payee records are stored under, mirrored here. */
export function normalizePayeeName(value: string): string {
  return value.trim().replaceAll(/\s+/gu, ' ').toLocaleLowerCase();
}

/** The payee whose name matches exactly once normalized, if there is one. */
export function exactPayeeMatch(name: string, payees: PayeeResponse[]): PayeeResponse | undefined {
  const normalized = normalizePayeeName(name);
  if (normalized === '') return undefined;
  return payees.find((payee) => normalizePayeeName(payee.name) === normalized);
}

const MAX_SUGGESTIONS = 5;

/**
 * Near matches for a name no payee has, best first.
 *
 * Fuzzy rather than substring, because the case this exists for is a typo or a
 * word order the user did not use last time — "Markt Hall" and "Hall Market"
 * both need to find "Market Hall", and neither contains it.
 */
export function payeeSuggestions(name: string, payees: PayeeResponse[]): PayeeResponse[] {
  const query = name.trim();
  if (query === '' || payees.length === 0) return [];

  const index = new MiniSearch<PayeeResponse>({
    fields: ['name'],
    storeFields: ['id'],
    searchOptions: {
      // A payee list is small, so a wide net costs nothing, and a near miss
      // being absent is exactly what pushes someone into creating a duplicate.
      prefix: true,
      fuzzy: 0.3
    }
  });
  index.addAll(payees);

  const byID = new Map(payees.map((payee) => [payee.id, payee]));
  const matches: PayeeResponse[] = [];
  for (const result of index.search(query)) {
    const payee = byID.get(result.id as number);
    if (payee) matches.push(payee);
    if (matches.length === MAX_SUGGESTIONS) break;
  }
  return matches;
}
