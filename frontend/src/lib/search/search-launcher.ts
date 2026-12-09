import type { SearchResult, SearchScope } from './search-model.ts';

// The one mounted search that owns the shortcuts (the header's, or Home's
// command bar) registers here, so other UI such as the object switcher ([#19](https://github.com/Rekenraam/rekenraam/issues/19)) can
// open that same search with a scope chip and its own selection handler
// instead of mounting a second index, fetcher or result list.

export type SearchRequest = {
  scope?: SearchScope;
  onSelect?: (item: SearchResult) => void | Promise<void>;
  /**
   * Narrows the requested scope to the objects this caller can take, such as
   * Reconcile's reconcilable accounts ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). It applies only while that scope
   * is shown: removing the chip gives ordinary search, unfiltered.
   */
  filter?: (item: SearchResult) => boolean;
};

let owner: ((request: SearchRequest) => boolean) | undefined;

/** Registers the shortcut owner; the returned undo only clears this owner. */
export function registerSearchOwner(open: (request: SearchRequest) => boolean): () => void {
  owner = open;
  return () => { if (owner === open) owner = undefined; };
}

/** Opens the shared search; false when none is mounted or a modal owns the keyboard. */
export function openSearch(request: SearchRequest = {}): boolean {
  return owner?.(request) ?? false;
}
