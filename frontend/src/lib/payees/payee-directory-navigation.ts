import type { ReadonlyURLSearchParams } from '$app/state';

export type PayeeDirectorySelection = {
  q: string;
  cursor?: string;
  previousCursors: string[];
};

export type PayeeDirectoryChange =
  | { kind: 'filter'; q: string }
  | { kind: 'next'; cursor: string }
  | { kind: 'previous' };

export function readPayeeDirectorySelection(
  params: ReadonlyURLSearchParams,
  saved?: PayeeDirectorySelection
): PayeeDirectorySelection {
  const q = params.get('q')?.trim() ?? '';
  const cursor = params.get('cursor') || undefined;
  // The URL stands on its own. The history entry remembers earlier cursors
  // when this page was reached by paging through this same search.
  const previousCursors = cursor && saved?.cursor === cursor && saved.q === q
    ? saved.previousCursors
    : [];
  return { q, cursor, previousCursors };
}

export function changePayeeDirectorySelection(
  current: PayeeDirectorySelection,
  change: PayeeDirectoryChange
): PayeeDirectorySelection {
  switch (change.kind) {
    case 'filter': {
      const q = change.q.trim();
      return q === current.q ? current : { q, previousCursors: [] };
    }
    case 'next':
      return {
        ...current,
        cursor: change.cursor,
        previousCursors: current.cursor ? [...current.previousCursors, current.cursor] : []
      };
    case 'previous':
      return {
        ...current,
        cursor: current.previousCursors.at(-1),
        previousCursors: current.previousCursors.slice(0, -1)
      };
  }
}

export function payeeDirectoryURL(href: string, { q, cursor }: PayeeDirectorySelection): URL {
  const url = new URL(href);
  for (const [key, value] of Object.entries({ q, cursor })) {
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
  }
  return url;
}
