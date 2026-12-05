import type { SearchCatalogItem } from '#lib/api/search.ts';
import { accountLabelFromParts } from '#lib/accounts/account-labels.ts';
import { builtinCategoryLabel } from '#lib/categories/category-labels.ts';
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

export function searchItems(catalog: SearchCatalogItem[], hidden: boolean, locale = 'en'): SearchResult[] {
  const countries = new Intl.DisplayNames([locale], { type: 'region' });
  const pages: SearchResult[] = routes.filter(route => !route.legacy && !route.route.includes('[')).map(route => {
    const section = sectionFor(route.section)?.title() ?? (route.section === 'settings' ? m.settings_title() : '');
    return { id: `page:${route.route}`, group: 'page', title: route.titleKey === 'nav_overview' ? section : route.title(),
      detail: section, href: route.route, keywords: routeSearchKeywords(route).join(' ') };
  });
  const objects: SearchResult[] = catalog.map(item => {
    const institution = item.kind === 'account' ? institutionSection(item, countries) : undefined;
    return {
      id: `${item.kind}:${item.id}`, group: item.kind, objectId: item.id, section: institution?.section,
      title: item.kind === 'account'
        ? accountLabelFromParts({ id: item.id, name: item.name, code: item.code, starterKey: item.starter_key, currencyCode: item.currency_code })
        : item.name.trim() || (item.builtin_key ? builtinCategoryLabel(item.builtin_key) : item.code.trim()) || `#${item.id}`,
      keywords: `${item.code} ${item.account_kind} ${institution?.keywords ?? ''}`.trim(),
      detail: item.kind === 'category' && item.builtin_key ? undefined : item.code.trim(), inactive: item.status !== 'active',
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
