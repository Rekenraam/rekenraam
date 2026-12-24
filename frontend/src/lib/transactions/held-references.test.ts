import { describe, expect, it } from 'vitest';
import { m } from '#lib/paraglide/messages.js';
import { heldAccountLabel, heldAccounts, heldLineChoice, inactiveHeld, isHeldCategory, accountPickerShows, type HeldAccount } from './held-references.ts';

function held(account_id: number, account_class: HeldAccount['account_class'], account_status: HeldAccount['account_status'], name: string | null, extra: Partial<HeldAccount> = {}): HeldAccount {
  return {
    account_id, account_class, account_status, account_name: name, account_code: null, account_system_role: null,
    account_builtin_key: null, account_starter_key: null, account_currency_code: null, ...extra
  };
}

const checking = held(1, 'asset', 'active', 'Checking');
const groceries = held(2, 'expense', 'archived', 'Groceries');
const savings = held(3, 'asset', 'closed', 'Savings');
const oldCard = held(4, 'liability', 'archived', 'Old card');
const clearing = held(5, 'asset', 'active', null, { account_system_role: 'transfer_clearing' });

describe('heldAccounts (https://github.com/Rekenraam/rekenraam/issues/83)', () => {
  it('keys every posting account by ID across journal entries, once each', () => {
    const map = heldAccounts([{ postings: [checking, groceries] }, { postings: [savings, groceries] }]);
    expect([...map.keys()]).toEqual([1, 2, 3]);
    expect(map.get(2)).toBe(groceries);
  });

  it('is empty for a new entry', () => {
    expect(heldAccounts(undefined).size).toBe(0);
  });
});

describe('heldAccountLabel', () => {
  it('names an archived category and a closed account with their status', () => {
    expect(heldAccountLabel(groceries)).toBe(m.transactions_reference_archived({ name: 'Groceries' }));
    expect(heldAccountLabel(savings)).toBe(m.transactions_reference_closed({ name: 'Savings' }));
    expect(heldAccountLabel(groceries)).toContain('Groceries');
  });

  it('names an active account plainly', () => {
    expect(heldAccountLabel(checking)).toBe('Checking');
  });

  it('says that an active account with Allow postings off takes no new entries, and keeps a stronger status', () => {
    expect(heldAccountLabel(checking, true)).toBe(m.transactions_reference_no_new_entries({ name: 'Checking' }));
    expect(heldAccountLabel(savings, true)).toBe(m.transactions_reference_closed({ name: 'Savings' }));
  });

  it('localizes an unnamed built-in category, never its raw ID', () => {
    const label = heldAccountLabel(held(6, 'expense', 'archived', null, { account_builtin_key: 'groceries' }));
    expect(label).not.toContain('6');
    expect(label).not.toBe(m.transactions_reference_archived({ name: '' }));
  });
});

describe('isHeldCategory', () => {
  it('reads the posting class, not the active catalog', () => {
    expect(isHeldCategory(groceries)).toBe(true);
    expect(isHeldCategory(held(7, 'income', 'archived', 'Bonus'))).toBe(true);
    expect(isHeldCategory(checking)).toBe(false);
    expect(isHeldCategory(held(8, 'expense', 'active', null, { account_system_role: 'unassigned_expense' }))).toBe(false);
    expect(isHeldCategory(undefined)).toBe(false);
  });
});

describe('inactiveHeld', () => {
  const map = heldAccounts([{ postings: [checking, groceries, savings] }]);
  it('returns what the transaction read reports closed or archived, whatever a cached catalog says', () => {
    expect(inactiveHeld(map, groceries.account_id)).toBe(groceries);
    expect(inactiveHeld(map, savings.account_id)).toBe(savings);
  });
  it('leaves an active held account and an account the transaction does not hold to the catalog', () => {
    expect(inactiveHeld(map, checking.account_id)).toBeUndefined();
    expect(inactiveHeld(map, 99)).toBeUndefined();
  });
});

describe('accountPickerShows', () => {
  const map = heldAccounts([{ postings: [checking, groceries, savings, oldCard] }]);
  it('keeps a closed or archived account in the split, where its line names it', () => {
    expect(accountPickerShows(map, savings.account_id)).toBe(false);
    expect(accountPickerShows(map, oldCard.account_id)).toBe(false);
  });
  it('lets an active held account or a newly chosen one use the simple form', () => {
    expect(accountPickerShows(map, checking.account_id)).toBe(true);
    expect(accountPickerShows(map, 99)).toBe(true);
  });
});

describe('heldLineChoice', () => {
  const map = heldAccounts([{ postings: [checking, groceries, savings, clearing] }]);
  const choices = new Set([1, 10, 11]);
  it('offers a held account the choices leave out on the line that holds it', () => {
    expect(heldLineChoice(map, choices, '2')).toBe(groceries);
    expect(heldLineChoice(map, choices, '3')).toBe(savings);
  });
  it('adds nothing for a listed account, an empty line or an account the entry never held', () => {
    expect(heldLineChoice(map, choices, '1')).toBeUndefined();
    expect(heldLineChoice(map, choices, '')).toBeUndefined();
    expect(heldLineChoice(map, choices, '42')).toBeUndefined();
  });
});
