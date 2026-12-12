import { accountOptionLabel, institutionCountryLabel } from '#lib/accounts/account-labels.ts';
import type { AccountResponse } from '#lib/api/accounts.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import { categoryTypeLabel, categoryTypeRank } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';
import { nameCollator } from '#lib/i18n/name-order.ts';
import { normalizeSearch } from '#lib/search/search-model.ts';

type AccountOption = { value: string; label: string };
export type EntryAccountGroup = {
  key: string;
  label: string;
  searchText: string;
  options: AccountOption[];
};

function accountGroup(account: AccountResponse, institutions: ReadonlyMap<number, InstitutionResponse>, countries: Intl.DisplayNames) {
  if (account.is_system) {
    return { key: 'system', label: m.transactions_group_system_accounts(), rank: 6 };
  }
  switch (account.account_class) {
    case 'income':
    case 'expense':
      return { key: account.account_class, label: categoryTypeLabel(account.account_class), rank: 2 + categoryTypeRank(account.account_class) };
    case 'equity':
      return { key: 'equity', label: m.account_class_equity(), rank: 5 };
  }
  if (account.institution_id === undefined) {
    return { key: 'no-institution', label: m.accounts_group_no_institution(), rank: 2 };
  }
  const institution = institutions.get(account.institution_id);
  if (!institution) {
    return { key: 'unknown-institution', label: m.accounts_group_unknown_institution(), rank: 1 };
  }
  const country = institution.country_code ? institutionCountryLabel(institution, countries) : undefined;
  return {
    key: `institution:${institution.id}`,
    label: country ? `${institution.name} · ${country}` : institution.name,
    keywords: [institution.name, country, institution.country_code].filter(Boolean).join(' '),
    rank: 0
  };
}

export function entryAccountGroups(
  accounts: readonly AccountResponse[],
  catalog: readonly AccountResponse[],
  institutions: readonly InstitutionResponse[],
  locale: string
): EntryAccountGroup[] {
  const institutionsByID = new Map(institutions.map(institution => [institution.id, institution]));
  const countries = new Intl.DisplayNames(locale, { type: 'region' });
  const groups = new Map<string, EntryAccountGroup & { rank: number }>();
  // The label cache is keyed by list identity. Rebuild the list when its
  // catalog, institutions or locale changes, and share it across the options.
  const choices = [...accounts];
  for (const account of choices) {
    const { key, label, rank, keywords } = accountGroup(account, institutionsByID, countries);
    let group = groups.get(key);
    if (!group) {
      group = { key, label, rank, searchText: normalizeSearch(keywords ?? label), options: [] };
      groups.set(key, group);
    }
    group.options.push({ value: String(account.id), label: accountOptionLabel(account, choices, catalog, institutions) });
  }
  const names = nameCollator(locale);
  return [...groups.values()].sort((a, b) => a.rank - b.rank || names.compare(a.label, b.label));
}

export function filterEntryAccountGroups(groups: readonly EntryAccountGroup[], query: string, value: string) {
  const term = normalizeSearch(query);
  let matches = 0;
  const filtered = groups.flatMap(group => {
    const wholeGroupMatches = group.searchText.includes(term);
    const options = group.options.filter(option => {
      const matched = wholeGroupMatches || normalizeSearch(option.label).includes(term);
      if (matched) matches++;
      // Narrowing the next choice must never clear the current posting.
      return matched || option.value === value;
    });
    return options.length ? [{ ...group, options }] : [];
  });
  return { groups: filtered, matches };
}
