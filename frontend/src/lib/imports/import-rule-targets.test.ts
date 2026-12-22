import { describe, expect, it } from 'vitest';
import type { CategoryResponse } from '#lib/api/categories.ts';
import type { ImportRule } from '#lib/api/import-rules.ts';
import type { TagResponse } from '#lib/api/tags.ts';
import {
  categoryChoices,
  retiredTargets,
  ruleCategory,
  ruleCategoryName,
  rulePayee,
  ruleSkipped,
  ruleTags,
  tagChoices
} from './import-rule-targets';

function rule(overrides: Partial<ImportRule> = {}): ImportRule {
  return {
    id: 1, name: 'Rule', priority: 100, enabled: true, match_field: 'payee', contains_text: 'shop',
    tag_ids: [], tags: [], applicable: true, created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
    ...overrides
  };
}

function category(id: number, name: string, overrides: Partial<CategoryResponse> = {}): CategoryResponse {
  return {
    id, book_id: 1, status: 'active', name, category_type: 'expense', allows_postings: true, is_builtin: false,
    is_starter: false, metadata: {}, opened_on: '0001-01-01', effective_from: '0001-01-01',
    ...overrides
  } as CategoryResponse;
}

function tag(id: number, name: string, status: TagResponse['status'] = 'active'): TagResponse {
  return { id, name, status } as TagResponse;
}

const retiredEverything = rule({
  category_id: 7, category_name: 'Old hobby', category_state: 'archived',
  payee_id: 8, payee_name: 'Closed shop',
  tag_ids: [9, 10], tags: [{ id: 9, name: 'Old project', state: 'archived' }, { id: 10, name: 'Kept', state: 'active' }],
  applicable: false
});

describe('import rule targets', () => {
  it('names every retired target from the rule, not from a catalog', () => {
    expect(retiredTargets(retiredEverything)).toEqual([
      { kind: 'category', id: 7, name: 'Old hobby', state: 'archived' },
      { kind: 'tag', id: 9, name: 'Old project', state: 'archived' }
    ]);
    expect(retiredTargets(rule({ category_id: 3, category_name: 'Food', category_state: 'active' }))).toEqual([]);
  });

  it('calls only an enabled, inapplicable rule skipped', () => {
    expect(ruleSkipped(retiredEverything)).toBe(true);
    expect(ruleSkipped({ ...retiredEverything, enabled: false })).toBe(false);
    expect(ruleSkipped(rule())).toBe(false);
  });

  it('labels a built-in category by its key and never as a blank name', () => {
    expect(ruleCategoryName({ category_id: 4, category_builtin_key: 'expense.other', category_code: 'expense_other' })).not.toBe('');
    expect(ruleCategoryName({ category_id: 4, category_builtin_key: 'expense.other', category_code: 'expense_other' })).not.toBe('expense_other');
    expect(ruleCategoryName({ category_id: 4, category_name: 'Renamed', category_builtin_key: 'expense.other' })).toBe('Renamed');
    expect(ruleCategoryName({ category_id: 4, category_code: 'misc' })).toBe('misc');
  });

  it('offers a retired category only as the rule\'s own choice, even when a cached catalog lists it active', () => {
    const catalog = [
      category(3, 'Food'),
      category(7, 'Old hobby'),
      category(11, 'Parent group', { allows_postings: false }),
      category(12, 'Gone', { status: 'archived' })
    ];
    const choices = categoryChoices(catalog, ruleCategory(retiredEverything));
    expect(choices.map((choice) => [choice.id, choice.state])).toEqual([[7, 'archived'], [3, 'active']]);
    expect(choices[0].label).not.toBe('Old hobby');
    expect(choices[0].label).toContain('Old hobby');
    // A new rule gets eligible categories only.
    expect(categoryChoices(catalog, undefined).map((choice) => choice.id)).toEqual([3, 7]);
  });

  it('keeps an active held category in its catalog place, and adds one the catalog lacks', () => {
    const catalog = [category(3, 'Food'), category(5, 'Travel')];
    const held = ruleCategory(rule({ category_id: 5, category_name: 'Travel', category_state: 'active' }));
    expect(categoryChoices(catalog, held).map((choice) => choice.id)).toEqual([3, 5]);
    const missing = ruleCategory(rule({ category_id: 6, category_name: 'Past the catalog', category_state: 'active' }));
    expect(categoryChoices(catalog, missing).map((choice) => [choice.id, choice.label])).toEqual([[6, 'Past the catalog'], [3, 'Food'], [5, 'Travel']]);
  });

  it('offers held retired tags beside the active ones without repeating them', () => {
    const catalog = [tag(9, 'Old project'), tag(10, 'Kept'), tag(11, 'Fresh'), tag(12, 'Elsewhere', 'archived')];
    const choices = tagChoices(catalog, ruleTags(retiredEverything));
    expect(choices.map((choice) => [choice.id, choice.state])).toEqual([[9, 'archived'], [10, 'active'], [11, 'active']]);
    expect(choices[0].label).toContain('Old project');
    expect(choices[0].label).not.toBe('Old project');
    expect(tagChoices(catalog, []).map((choice) => choice.id)).toEqual([9, 10, 11]);
  });

  it('marks a payee unavailable only while the rule carries no name for it', () => {
    expect(rulePayee(retiredEverything)).toEqual({ kind: 'payee', id: 8, name: 'Closed shop', state: 'active' });
    const notInEffect = rule({ payee_id: 8, applicable: false });
    expect(retiredTargets(notInEffect)).toEqual([{ kind: 'payee', id: 8, name: '#8', state: 'unavailable' }]);
    expect(rulePayee(rule())).toBeUndefined();
  });
});
