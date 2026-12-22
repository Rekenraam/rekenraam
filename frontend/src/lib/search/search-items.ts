import type { SearchCatalogItem } from '#lib/api/search.ts';
import { accountLabelFromParts, accountStatusLabel, ownerAccountCode } from '#lib/accounts/account-labels.ts';
import { builtinCategoryLabel, categoryTypeLabel, categoryTypeRank, type CategoryType } from '#lib/categories/category-labels.ts';
import { nameCollator } from '#lib/i18n/name-order.ts';
import { routes, routeSearchKeywords, sectionFor } from '#lib/navigation/routes.ts';
import { m } from '#lib/paraglide/messages.js';
import { payeeTransactionsHref } from '#lib/transactions/transaction-url-filters.ts';
import { optionReading } from '#lib/components/option-labels.ts';
import type { SearchResult, SearchSection } from './search-model.ts';

// An account's institution groups the account switcher and makes the account
// findable by the institution's name and country ([#19](https://github.com/Rekenraam/rekenraam/issues/19), review D11).
function institutionSection(item: SearchCatalogItem, countries: Intl.DisplayNames): { section: SearchSection; keywords: string } {
  if (!item.institution_id) {
    return { section: { key: 'institution:none', label: m.accounts_group_no_institution(), last: true }, keywords: '' };
  }
  const code = item.institution_country_code;
  const country = code ? (countries.of(code) ?? code) : undefined;
  return {
    section: { key: `institution:${item.institution_id}`, label: item.institution_name ?? m.accounts_group_unknown_institution(), detail: country },
    keywords: [item.institution_name, code, country].filter(Boolean).join(' ')
  };
}

// Instruments are listed held first ([#19](https://github.com/Rekenraam/rekenraam/issues/19)): those with an open position, then the
// rest, each by name. Holding is a fact the catalog carries, never a quantity.
function instrumentSection(item: SearchCatalogItem): SearchSection {
  return item.held
    ? { key: 'instrument:held', label: m.search_instruments_held(), rank: 0 }
    : { key: 'instrument:not-held', label: m.search_instruments_not_held(), rank: 1 };
}

type CategoryPlace = { section: SearchSection; order?: number; depth?: number; path: string[] };

// Categories are listed as a tree under their type, income first, as the
// Categories page lists them ([#19](https://github.com/Rekenraam/rekenraam/issues/19)): each one after its parent, siblings by name.
// Order and depth follow the categories shown, so an active child of a
// hidden (archived) parent is listed at the top level, as on that page. A
// parent of another type, or one missing from the catalog, makes a top
// level. Siblings sort with the Categories page's name collator, numbers by
// value. `path` holds every ancestor's title, hidden ones included, outermost
// first, so search still finds a category by its full path; an archived
// ancestor is marked, so *Home › Water* and *Home (Archived) › Water* differ
// (review round 2).
function categoryTree(
  categories: SearchCatalogItem[], titleOf: (item: SearchCatalogItem) => string, locale: string, includeInactive: boolean
): Map<number, CategoryPlace> {
  const byID = new Map(categories.map(item => [item.id, item]));
  const parentOf = (item: SearchCatalogItem) => {
    const parent = item.parent_category_id ? byID.get(item.parent_category_id) : undefined;
    return parent && parent.account_kind === item.account_kind ? parent : undefined;
  };
  const places = new Map<number, CategoryPlace>();
  for (const item of categories) {
    const type = item.account_kind as CategoryType;
    const path: string[] = [];
    const seen = new Set([item.id]);
    for (let parent = parentOf(item); parent && !seen.has(parent.id); parent = parentOf(parent)) {
      seen.add(parent.id);
      const title = titleOf(parent);
      const inactive = inactiveStatus(parent);
      path.unshift(inactive ? m.search_path_inactive({ name: title, status: accountStatusLabel(inactive) }) : title);
    }
    places.set(item.id, { section: { key: `category-type:${type}`, label: categoryTypeLabel(type), rank: categoryTypeRank(type) }, path });
  }
  const shown = categories.filter(item => includeInactive || !inactiveStatus(item));
  const shownIDs = new Set(shown.map(item => item.id));
  const children = new Map<number | undefined, SearchCatalogItem[]>();
  for (const item of shown) {
    const parent = parentOf(item)?.id;
    const key = parent !== undefined && shownIDs.has(parent) ? parent : undefined;
    children.set(key, [...(children.get(key) ?? []), item]);
  }
  const collator = nameCollator(locale);
  const sortedByTitle = (items: SearchCatalogItem[]) =>
    items.toSorted((a, b) => collator.compare(titleOf(a), titleOf(b)) || a.id - b.id);
  let order = 0;
  const visit = (item: SearchCatalogItem, depth: number) => {
    const place = places.get(item.id)!;
    if (place.order !== undefined) return;
    place.order = order++;
    place.depth = depth;
    for (const child of sortedByTitle(children.get(item.id) ?? [])) visit(child, depth + 1);
  };
  for (const root of sortedByTitle(children.get(undefined) ?? [])) visit(root, 0);
  // A cycle has no top level; list what it left out at the top level.
  for (const item of sortedByTitle(shown)) visit(item, 0);
  return places;
}

/** A payee has no status, so it is always active (https://github.com/Rekenraam/rekenraam/issues/185). */
function inactiveStatus(item: SearchCatalogItem) {
  return item.status === 'active' || item.status === null ? undefined : item.status;
}

function objectTitle(item: SearchCatalogItem): string {
  return item.kind === 'account'
    ? accountLabelFromParts({ id: item.id, name: item.name, code: item.code, starterKey: item.starter_key, currencyCode: item.currency_code })
    : item.name.trim() || (item.builtin_key ? builtinCategoryLabel(item.builtin_key) : item.code.trim()) || `#${item.id}`;
}

// Objects of one kind that still read the same each end their detail with
// their number, so the pick is never a guess (review round 2, PR 126). An
// option is read as its title then its detail, so the whole text is compared,
// with spacing, case, accents and invisible format characters (a zero-width
// space, removed before trimming, review round 4) set aside as a listener
// hears them (`optionReading`, which every option list shares): *Fees* coded
// *invoice* reads as an uncoded *Fees invoice* (round 3). A number can itself echo another title (*Fees #120*), so the
// check repeats until no unnumbered option reads like another.
function numberNamesakes(objects: SearchResult[]) {
  const reading = (item: SearchResult) => `${item.group}\u0000${optionReading(`${item.title} ${item.detail ?? ''}`)}`;
  const numbered = new Set<SearchResult>();
  for (let changed = true; changed;) {
    changed = false;
    const counts = new Map<string, number>();
    for (const item of objects) counts.set(reading(item), (counts.get(reading(item)) ?? 0) + 1);
    for (const item of objects.filter(item => !numbered.has(item) && counts.get(reading(item))! > 1)) {
      item.detail = [item.detail, m.search_object_number({ id: item.objectId! })].filter(Boolean).join(' · ');
      numbered.add(item);
      changed = true;
    }
  }
}

/** `includeInactive` lays out trees for closed and archived objects shown too. */
export function searchItems(catalog: SearchCatalogItem[], hidden: boolean, locale = 'en', includeInactive = false): SearchResult[] {
  const countries = new Intl.DisplayNames([locale], { type: 'region' });
  const pages: SearchResult[] = routes.filter(route => !route.legacy && !route.route.includes('[')).map(route => {
    const section = sectionFor(route.section)?.title() ?? (route.section === 'settings' ? m.settings_title() : '');
    return { id: `page:${route.route}`, group: 'page', title: route.titleKey === 'nav_overview' ? section : route.title(),
      detail: section, href: route.route, keywords: routeSearchKeywords(route).join(' ') };
  });
  const tree = categoryTree(catalog.filter(item => item.kind === 'category'), objectTitle, locale, includeInactive);
  const objects: SearchResult[] = catalog.map(item => {
    const institution = item.kind === 'account' ? institutionSection(item, countries) : undefined;
    const place = item.kind === 'category' ? tree.get(item.id) : undefined;
    // A nested category's detail leads with its parent path, which search
    // matches too; a closed or archived object's ends with its status, so it
    // is never told from an active namesake by its code alone. A starter
    // account's generated code is never a detail, but search still finds it.
    const code = item.kind === 'category' && item.builtin_key ? undefined
      : item.kind === 'account' ? ownerAccountCode({ code: item.code, starterKey: item.starter_key, currencyCode: item.currency_code })
      : item.code.trim();
    const inactive = inactiveStatus(item);
    const status = inactive && accountStatusLabel(inactive);
    return {
      id: `${item.kind}:${item.id}`, group: item.kind, objectId: item.id,
      section: institution?.section ?? place?.section ?? (item.kind === 'instrument' ? instrumentSection(item) : undefined),
      order: place?.order, depth: place?.depth, title: objectTitle(item),
      keywords: `${item.code} ${item.account_kind} ${institution?.keywords ?? ''}`.trim(),
      detail: [place?.path.join(' › '), code, status].filter(Boolean).join(' · ') || undefined, inactive: !!inactive,
      href: item.kind === 'account' ? `/app/ledger/accounts/${item.id}/register`
        : item.kind === 'category' ? `/app/ledger/categories/${item.id}`
        : item.kind === 'payee' ? payeeTransactionsHref(item.id) : `/app/investments/instruments/${item.id}`
    } satisfies SearchResult;
  });
  numberNamesakes(objects);
  const commands: SearchResult[] = [
    { id: 'command:add', group: 'command', title: m.transactions_form_create_title(), keywords: m.transactions_entry_search_keywords(), command: 'add-transaction' },
    { id: 'command:transfer', group: 'command', title: m.home_shortcut_transfer(), command: 'add-transfer' },
    { id: 'command:amounts', group: 'command', title: hidden ? m.search_show_amounts() : m.nav_hide_amounts(), command: 'hide-amounts' },
    { id: 'command:theme', group: 'command', title: m.search_switch_theme(), command: 'theme' }
  ];
  return [...pages, ...objects, ...commands];
}
