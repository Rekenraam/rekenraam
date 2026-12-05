import MiniSearch from 'minisearch';
import { nameCollator } from '#lib/i18n/name-order.ts';

export const searchGroups = ['page', 'account', 'category', 'instrument', 'payee', 'command'] as const;
export type SearchGroup = typeof searchGroups[number];
export type SearchScope = SearchGroup | 'all';
export type SearchResult = {
  id: string;
  group: SearchGroup;
  title: string;
  detail?: string;
  keywords?: string;
  href?: string;
  command?: 'add-transaction' | 'add-transfer' | 'hide-amounts' | 'theme';
  inactive?: boolean;
  /** The object's own ID, so a switcher can reopen its page for it ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). */
  objectId?: number;
  /** Its subgroup when listed alone, such as an account's institution ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). */
  section?: SearchSection;
  /** Its place when browsing its section, such as a category's tree order ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). */
  order?: number;
  /** Its depth in that tree, drawn as an indent while browsing. */
  depth?: number;
};
/** `rank` orders sections before their labels; `last` ones come after all others. */
export type SearchSection = { key: string; label: string; detail?: string; last?: boolean; rank?: number };

export function normalizeSearch(value: string): string {
  return value.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().trim();
}

/** Small reference sets only; never transaction history. Build once per catalog/locale. */
export function createSearchIndex(items: SearchResult[]) {
  const index = new MiniSearch<SearchResult>({
    fields: ['title', 'detail', 'keywords'],
    processTerm: normalizeSearch,
    searchOptions: { combineWith: 'AND', prefix: true, fuzzy: 0.2, boost: { title: 3 } }
  });
  index.addAll(items);
  return index;
}

/** Stable grouped results, exact names before prefix/fuzzy matches within a group. */
export function searchResults(
  items: SearchResult[], index: MiniSearch<SearchResult>, query: string,
  scope: SearchScope = 'all', includeInactive = false, locale = 'en'
): SearchResult[] {
  const term = normalizeSearch(query);
  const names = nameCollator(locale);
  const scores = new Map(term ? index.search(term).map(item => [item.id, item.score]) : []);
  const rank = (item: SearchResult) => {
    const title = normalizeSearch(item.title);
    return title === term ? 3 : title.startsWith(term) ? 2 : 1;
  };
  return items.filter(item => {
    if (scope !== 'all' && item.group !== scope) return false;
    if (item.inactive && !includeInactive) return false;
    if (!term) return scope !== 'all' || item.group === 'page' || item.group === 'command';
    // Literal substring supports tickers and names with punctuation too.
    return scores.has(item.id) || normalizeSearch(`${item.title} ${item.detail ?? ''} ${item.keywords ?? ''}`).includes(term);
  }).sort((a, b) => searchGroups.indexOf(a.group) - searchGroups.indexOf(b.group)
    || (term ? rank(b) - rank(a) || (scores.get(b.id) ?? 0) - (scores.get(a.id) ?? 0) : 0)
    || names.compare(a.title, b.title) || a.id.localeCompare(b.id));
}

/**
 * Orders one kind's results by their sections (by rank, then label, `last`
 * ones after), keeping each item's `order` or else the search order inside
 * each, so a scoped list can show them as consecutive groups before any limit
 * is applied ([#19](https://github.com/Rekenraam/rekenraam/issues/19)).
 */
export function sectionOrder(items: SearchResult[], locale = 'en'): SearchResult[] {
  const position = new Map(items.map((item, index) => [item.id, index]));
  const names = nameCollator(locale);
  return [...items].sort((a, b) => {
    if (!a.section || !b.section) return (position.get(a.id) ?? 0) - (position.get(b.id) ?? 0);
    return Number(!!a.section.last) - Number(!!b.section.last)
      || (a.section.rank ?? 0) - (b.section.rank ?? 0)
      || names.compare(a.section.label, b.section.label)
      || a.section.key.localeCompare(b.section.key)
      || (a.order ?? 0) - (b.order ?? 0)
      || (position.get(a.id) ?? 0) - (position.get(b.id) ?? 0);
  });
}

/**
 * The results a list shows, in drawing order; the first is the one Enter
 * takes before the arrow keys move. Each group shows at most `limit`.
 * Sectioned groups (one kind listed alone) are drawn by section: browsing
 * lists whole sections in their order ([#19](https://github.com/Rekenraam/rekenraam/issues/19)), while a typed query
 * keeps its `limit` best matches and draws each section where its best match
 * ranks, so the best match is listed, first and in view.
 */
export function shownResults(
  matches: SearchResult[], limit: number,
  options: { sectioned: boolean; typed: boolean; locale?: string }
): SearchResult[] {
  const { sectioned, typed, locale = 'en' } = options;
  return searchGroups.flatMap(group => {
    const all = matches.filter(item => item.group === group);
    if (!sectioned) return all.slice(0, limit);
    return typed ? bestSectionsFirst(all.slice(0, limit)) : sectionOrder(all, locale).slice(0, limit);
  });
}

// Ranked results regrouped by section, each section placed at its best member.
function bestSectionsFirst(items: SearchResult[]): SearchResult[] {
  const key = (item: SearchResult) => item.section?.key ?? item.id;
  const first = new Map<string, number>();
  items.forEach((item, index) => { if (!first.has(key(item))) first.set(key(item), index); });
  return items.map((item, index) => ({ item, index }))
    .sort((a, b) => first.get(key(a.item))! - first.get(key(b.item))! || a.index - b.index)
    .map(entry => entry.item);
}

/** Splits section-ordered results into their consecutive sections. */
export function searchSections(items: SearchResult[]): { section: SearchSection; items: SearchResult[] }[] {
  const sections: { section: SearchSection; items: SearchResult[] }[] = [];
  for (const item of items) {
    if (!item.section) continue;
    const last = sections.at(-1);
    if (last?.section.key === item.section.key) last.items.push(item);
    else sections.push({ section: item.section, items: [item] });
  }
  return sections;
}

export function isEditableTarget(target: EventTarget | null): boolean {
  return target !== null && target instanceof HTMLElement && (target.isContentEditable || !!target.closest('input, textarea, select, [role="textbox"], [role="combobox"]'));
}

export function searchShortcut(event: KeyboardEvent): boolean {
  if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey) return false;
  if ((event.ctrlKey || event.metaKey) && !event.shiftKey && event.key.toLowerCase() === 'k') return true;
  return event.key === '/' && !event.ctrlKey && !event.metaKey && !isEditableTarget(event.target);
}

/** Apple keyboards say ⌘ where others say Ctrl; both shortcuts work everywhere. */
export function applePlatform(platform: string): boolean {
  return /mac|iphone|ipad|ipod/i.test(platform);
}

/** The header button's shortcut hint and its aria-keyshortcuts value. */
export function searchShortcutHint(apple: boolean, ctrl: string): { label: string; keys: string } {
  return apple ? { label: '⌘ K', keys: 'Meta+K' } : { label: `${ctrl} K`, keys: 'Control+K' };
}
