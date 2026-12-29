// The instrument identifiers that quotes are fetched with.
const quoteIdentifiers = ['coingecko_id', 'twelve_data_symbol', 'yahoo_symbol'] as const;

type Identifiers = Record<string, unknown>;
export type ReplacedID = { identifier: string; id: string };

/** Saves of one editor that got no answer, so that may have been made. */
export type UnansweredSaves = { before: Identifiers; sent: Identifiers[] };

/**
 * The provider IDs a save changed or cleared: `previous` is what the server
 * says it replaced. An ID entered for the first time replaces none.
 *
 * When an earlier save got no answer but was made, this one replaced only what
 * that one had stored, so the IDs the earlier one replaced are named too.
 */
export function replacedIDs(previous: Identifiers | undefined, after: Identifiers, unanswered?: UnansweredSaves): ReplacedID[] {
  const made = unanswered?.sent.some((sent) => changed(sent, previous).length === 0 && changed(previous, sent).length === 0);
  return [...changed(previous, after), ...(made ? changed(unanswered?.before, after) : [])];
}

function changed(before: Identifiers | undefined, after: Identifiers | undefined): ReplacedID[] {
  return quoteIdentifiers.flatMap((identifier) => {
    const id = idOf(before, identifier);
    return id && id !== idOf(after, identifier) ? [{ identifier, id }] : [];
  });
}
function idOf(identifiers: Identifiers | undefined, key: string) {
  return String(identifiers?.[key] ?? '').trim();
}
