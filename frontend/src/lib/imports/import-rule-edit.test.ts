import { describe, expect, it } from 'vitest';
import type { ImportRule } from '#lib/api/import-rules.ts';
import { holdsEdit, type ImportRuleEdit } from './import-rule-edit';

const rule: ImportRule = {
  id: 1, name: 'Shop', priority: 10, enabled: true, match_field: 'payee', contains_text: 'shop',
  category_id: 3, tag_ids: [5, 6], tags: [], applicable: true,
  created_at: '2026-12-22T20:00:00Z', updated_at: '2026-12-22T20:00:00.5Z'
};
const edit: ImportRuleEdit = {
  name: 'Shop', priority: 10, enabled: true, match_field: 'payee', contains_text: 'shop', category_id: 3, tag_ids: [6, 5]
};

describe('holdsEdit', () => {
  it('recognises the edit whatever the tag order', () => {
    expect(holdsEdit(rule, edit)).toBe(true);
  });

  it('notices a difference in any field', () => {
    const changes: Partial<ImportRuleEdit>[] = [
      { name: 'Shops' }, { priority: 11 }, { enabled: false }, { match_field: 'description' }, { contains_text: 'store' },
      { category_id: 4 }, { category_id: undefined }, { payee_id: 9 }, { tag_ids: [5] }, { tag_ids: [5, 7] }, { tag_ids: [5, 6, 7] }
    ];
    for (const change of changes) {
      expect(holdsEdit(rule, { ...edit, ...change }), JSON.stringify(change)).toBe(false);
    }
  });
});
