import { describe, expect, it } from 'vitest';
import type { AccountResponse } from '#lib/api/accounts.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import { entryAccountGroups, filterEntryAccountGroups } from './entry-account-options.ts';

const day = '2026-01-01';
const timestamp = `${day}T00:00:00Z`;

function account(id: number, name: string, fields: Partial<AccountResponse> = {}): AccountResponse {
  return {
    id, version_id: id, name, book_id: 1, status: 'active', is_system: false, account_class: 'asset',
    account_kind: 'checking', allows_postings: true, has_activity: false, comment_markdown: '', metadata: {},
    opened_on: day, effective_from: day, change_reason: '', created_at: timestamp, updated_at: timestamp,
    ...fields
  };
}

function bank(id: number, name: string, country_code: string): InstitutionResponse {
  return {
    id, name, country_code, book_id: 1, status: 'active', kind: 'bank', address: {},
    comment_markdown: '', metadata: {}, effective_from: day, change_reason: '',
    created_at: timestamp, updated_at: timestamp
  };
}

const institutions = [bank(1, 'Boreal Bank', 'CA'), bank(2, 'Aster Bank', 'NL')];
const accounts = [
  account(1, 'Checking', { institution_id: 1 }),
  account(2, 'Checking', { institution_id: 2 }),
  account(3, 'Cash', { account_kind: 'cash' }),
  account(4, 'Groceries', { account_class: 'expense', account_kind: 'expense' }),
  account(5, 'Salary', { account_class: 'income', account_kind: 'income' }),
  account(6, 'Owner contributions', { account_class: 'equity', account_kind: 'equity' }),
  account(7, 'Clearing', { account_kind: 'receivable', is_system: true, system_role: 'transfer_clearing' })
];

const groups = () => entryAccountGroups(accounts, accounts, institutions, 'en');
const optionLabels = (result: ReturnType<typeof entryAccountGroups>) =>
  Object.fromEntries(result.map(group => [group.label, group.options.map(option => option.label)]));

describe('transaction entry account choices', () => {
  it('sorts institutions by name, distinguishes namesakes and groups other posting choices by type', () => {
    const choices = groups();
    expect(choices.map(group => group.label)).toEqual([
      'Aster Bank · Netherlands', 'Boreal Bank · Canada', 'No institution', 'Income', 'Expenses', 'Equity', 'System accounts'
    ]);
    expect(optionLabels(choices)).toEqual({
      'Aster Bank · Netherlands': ['Checking (Aster Bank)'],
      'Boreal Bank · Canada': ['Checking (Boreal Bank)'],
      'No institution': ['Cash'],
      Income: ['Salary'],
      Expenses: ['Groceries'],
      Equity: ['Owner contributions'],
      'System accounts': ['Transfer']
    });
    expect(optionLabels(filterEntryAccountGroups(choices, 'no institution', '').groups)).toEqual({
      'No institution': ['Cash']
    });
  });

  it('groups unresolved institutions under one header and still distinguishes their accounts', () => {
    const choices = entryAccountGroups(accounts, accounts, [], 'en');
    const unresolved = choices.filter(group => group.label === 'Unknown institution');
    expect(unresolved).toHaveLength(1);
    expect(unresolved[0].options.map(option => option.value)).toEqual(['1', '2']);
    expect(new Set(unresolved[0].options.map(option => option.label)).size).toBe(2);
  });

  it('shows all choices for a blank filter and matches account, institution and country text', () => {
    const choices = groups();
    expect(filterEntryAccountGroups(choices, '  ', '')).toEqual({ groups: choices, matches: accounts.length });
    expect(filterEntryAccountGroups(choices, 'CHECK', '').matches).toBe(2);
    for (const query of ['oreal', 'anada']) {
      expect(optionLabels(filterEntryAccountGroups(choices, query, '').groups)).toEqual({
        'Boreal Bank · Canada': ['Checking (Boreal Bank)']
      });
    }
    expect(optionLabels(filterEntryAccountGroups(choices, 'NL', '').groups)).toEqual({
      'Aster Bank · Netherlands': ['Checking (Aster Bank)']
    });
  });

  it('retains the selected option without counting it as a match', () => {
    const choices = groups();
    const shown = filterEntryAccountGroups(choices, 'missing account', '2');
    expect(shown.matches).toBe(0);
    expect(optionLabels(shown.groups)).toEqual({ 'Aster Bank · Netherlands': ['Checking (Aster Bank)'] });
  });
});
