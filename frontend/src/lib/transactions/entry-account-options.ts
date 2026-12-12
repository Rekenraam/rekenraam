import { accountInstitutionLabel, accountOptionLabel, institutionCountryLabel } from '#lib/accounts/account-labels.ts';
import type { AccountResponse } from '#lib/api/accounts.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import { nameCollator } from '#lib/i18n/name-order.ts';
import { normalizeSearch } from '#lib/search/search-model.ts';

type AccountOption = { value: string; label: string };
export type EntryAccountGroup = {
  institutionID: number | undefined;
  label: string;
  searchText: string;
  options: AccountOption[];
};

export function entryAccountGroups(
  accounts: readonly AccountResponse[],
  catalog: readonly AccountResponse[],
  institutions: readonly InstitutionResponse[],
  locale: string
): EntryAccountGroup[] {
  const institutionsByID = new Map(institutions.map(institution => [institution.id, institution]));
  const countries = new Intl.DisplayNames(locale, { type: 'region' });
  const groups = new Map<number | undefined, EntryAccountGroup>();
  // The label cache is keyed by list identity. Rebuild the list when its
  // catalog, institutions or locale changes, and share it across the options.
  const choices = [...accounts];
  for (const account of choices) {
    const institutionID = account.institution_id;
    let group = groups.get(institutionID);
    if (!group) {
      const institution = institutionID === undefined ? undefined : institutionsByID.get(institutionID);
      const name = accountInstitutionLabel(account, institutionsByID);
      const country = institution?.country_code ? institutionCountryLabel(institution, countries) : undefined;
      const label = country ? `${name} · ${country}` : name;
      group = { institutionID, label, searchText: normalizeSearch(`${name} ${country ?? ''} ${institution?.country_code ?? ''}`), options: [] };
      groups.set(institutionID, group);
    }
    group.options.push({ value: String(account.id), label: accountOptionLabel(account, choices, catalog, institutions) });
  }
  const names = nameCollator(locale);
  return [...groups.values()].sort((a, b) => Number(a.institutionID === undefined) - Number(b.institutionID === undefined)
    || names.compare(a.label, b.label));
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
