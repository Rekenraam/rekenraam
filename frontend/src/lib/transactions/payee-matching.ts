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
  const term = interaction === 'untouched' ? '' : trimPayeeName(name);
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
  const name = trimPayeeName(input.name);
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

/**
 * Go's unicode.IsSpace, which the server's strings.Fields splits on. It is
 * not JavaScript's \s: U+0085 is a space here and U+FEFF is not.
 */
const SERVER_SPACE_SET = '[\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000]';
const SERVER_SPACE = new RegExp(`${SERVER_SPACE_SET}+`, 'u');
const SERVER_SPACE_CHARACTER = new RegExp(`^${SERVER_SPACE_SET}$`, 'u');

/**
 * The server's strings.TrimSpace on a payee name. String.prototype.trim is
 * not it: it strips U+FEFF, which the server keeps as part of the name, and
 * keeps U+0085, which the server strips (PR #111 review). It scans inward
 * from both ends, so a long interior run of spaces costs nothing extra; an
 * edge regex retried its trailing match from every space in such a run and
 * grew quadratically. Every character in the set is one UTF-16 unit.
 */
export function trimPayeeName(value: string): string {
  let start = 0;
  let end = value.length;
  while (start < end && SERVER_SPACE_CHARACTER.test(value[start])) start++;
  while (end > start && SERVER_SPACE_CHARACTER.test(value[end - 1])) end--;
  return value.slice(start, end);
}

/**
 * Lowercases code point by code point with Unicode's simple mapping, as Go's
 * strings.ToLower does. A string's toLowerCase applies the full mapping,
 * which differs for U+0130 (İ to "i̇", not "i") and for a final sigma, and
 * toLocaleLowerCase depends on the browser's locale (a Turkish one turns "I"
 * into "ı"). One code point at a time, only U+0130 still differs.
 */
function lowerLikeServer(value: string): string {
  let lowered = '';
  for (const character of value) lowered += character === '\u0130' ? 'i' : character.toLowerCase();
  return lowered;
}

/**
 * The server's normalizePayeeNameForMatch, exactly: payee names compare
 * trimmed, with whitespace runs collapsed, lowercased. The editor decides
 * from it whether a typed name repeats the recorded one, so any disagreement
 * would let it link a payee the server would not (PR #111 review). Shared
 * vectors in backend/internal/app/testdata/payee_name_normalization.json
 * keep the two equal.
 */
export function normalizePayeeName(value: string): string {
  return value.split(SERVER_SPACE).filter((word) => word !== '').map(lowerLikeServer).join(' ');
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
