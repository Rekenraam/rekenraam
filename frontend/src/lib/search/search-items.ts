import type { SearchCatalogItem } from '#lib/api/search.ts';
import { accountLabelFromParts } from '#lib/accounts/account-labels.ts';
import { builtinCategoryLabel, categoryTypeLabel, categoryTypeRank, type CategoryType } from '#lib/categories/category-labels.ts';
import { routes, routeSearchKeywords, sectionFor } from '#lib/navigation/routes.ts';
import { m } from '#lib/paraglide/messages.js';
import { payeeTransactionsHref } from '#lib/transactions/transaction-url-filters.ts';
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

type CategoryPlace = { section: SearchSection; order: number; depth: number; path: string[] };

// Categories are listed as a tree under their type, income first, as the
// Categories page lists them ([#19](https://github.com/Rekenraam/rekenraam/issues/19)): each one after its parent, siblings by name.
// A parent of another type, or one missing from the catalog, makes a top
// level. `path` holds the ancestors' titles, outermost first.
function categoryTree(categories: SearchCatalogItem[], titleOf: (item: SearchCatalogItem) => string, locale: string): Map<number, CategoryPlace> {
  const byID = new Map(categories.map(item => [item.id, item]));
  const parentOf = (item: SearchCatalogItem) => {
    const parent = item.parent_category_id ? byID.get(item.parent_category_id) : undefined;
    return parent && parent.account_kind === item.account_kind ? parent : undefined;
  };
  const children = new Map<number | undefined, SearchCatalogItem[]>();
  for (const item of categories) {
    const parent = parentOf(item)?.id;
    children.set(parent, [...(children.get(parent) ?? []), item]);
  }
  const places = new Map<number, CategoryPlace>();
  const visit = (item: SearchCatalogItem, path: string[]) => {
    if (places.has(item.id)) return;
    const type = item.account_kind as CategoryType;
    places.set(item.id, {
      section: { key: `category-type:${type}`, label: categoryTypeLabel(type), rank: categoryTypeRank(type) },
      order: places.size, depth: path.length, path
    });
    for (const child of sortedByTitle(children.get(item.id) ?? [], titleOf, locale)) visit(child, [...path, titleOf(item)]);
  };
  for (const root of sortedByTitle(children.get(undefined) ?? [], titleOf, locale)) visit(root, []);
  // A cycle has no top level; list what it left out at the top level.
  for (const item of sortedByTitle(categories, titleOf, locale)) visit(item, []);
  return places;
}

function sortedByTitle(items: SearchCatalogItem[], titleOf: (item: SearchCatalogItem) => string, locale: string): SearchCatalogItem[] {
  return [...items].sort((a, b) => titleOf(a).localeCompare(titleOf(b), locale) || a.id - b.id);
}

function objectTitle(item: SearchCatalogItem): string {
  return item.kind === 'account'
    ? accountLabelFromParts({ id: item.id, name: item.name, code: item.code, starterKey: item.starter_key, currencyCode: item.currency_code })
    : item.name.trim() || (item.builtin_key ? builtinCategoryLabel(item.builtin_key) : item.code.trim()) || `#${item.id}`;
}

export function searchItems(catalog: SearchCatalogItem[], hidden: boolean, locale = 'en'): SearchResult[] {
  const countries = new Intl.DisplayNames([locale], { type: 'region' });
  const pages: SearchResult[] = routes.filter(route => !route.legacy && !route.route.includes('[')).map(route => {
    const section = sectionFor(route.section)?.title() ?? (route.section === 'settings' ? m.settings_title() : '');
    return { id: `page:${route.route}`, group: 'page', title: route.titleKey === 'nav_overview' ? section : route.title(),
      detail: section, href: route.route, keywords: routeSearchKeywords(route).join(' ') };
  });
  const tree = categoryTree(catalog.filter(item => item.kind === 'category'), objectTitle, locale);
  const objects: SearchResult[] = catalog.map(item => {
    const institution = item.kind === 'account' ? institutionSection(item, countries) : undefined;
    const place = item.kind === 'category' ? tree.get(item.id) : undefined;
    // A nested category's detail is its parent path, which search matches too.
    const code = item.kind === 'category' && item.builtin_key ? undefined : item.code.trim();
    return {
      id: `${item.kind}:${item.id}`, group: item.kind, objectId: item.id, section: institution?.section ?? place?.section,
      order: place?.order, depth: place?.depth, title: objectTitle(item),
      keywords: `${item.code} ${item.account_kind} ${institution?.keywords ?? ''}`.trim(),
      detail: place?.path.length ? place.path.join(' › ') : code, inactive: item.status !== 'active',
      href: item.kind === 'account' ? `/app/ledger/accounts/${item.id}/register`
        : item.kind === 'category' ? `/app/ledger/categories/${item.id}`
        : item.kind === 'payee' ? payeeTransactionsHref(item.id) : `/app/investments/instruments/${item.id}`
    } satisfies SearchResult;
  });
  const commands: SearchResult[] = [
    { id: 'command:add', group: 'command', title: m.transactions_form_create_title(), keywords: m.transactions_entry_search_keywords(), command: 'add-transaction' },
    { id: 'command:transfer', group: 'command', title: m.home_shortcut_transfer(), command: 'add-transfer' },
    { id: 'command:amounts', group: 'command', title: hidden ? m.search_show_amounts() : m.nav_hide_amounts(), command: 'hide-amounts' },
    { id: 'command:theme', group: 'command', title: m.search_switch_theme(), command: 'theme' }
  ];
  return [...pages, ...objects, ...commands];
}
