import type { ImportRule, UpdateImportRuleRequest } from '#lib/api/import-rules.ts';

/** Every field the Rules editor sends, without the version it was read at. */
export type ImportRuleEdit = Required<
  Pick<UpdateImportRuleRequest, 'name' | 'priority' | 'enabled' | 'match_field' | 'contains_text' | 'tag_ids'>
> &
  Pick<UpdateImportRuleRequest, 'category_id' | 'payee_id'>;

/**
 * Whether the stored rule is exactly what an edit asked for. A save whose
 * response was lost may have been applied; this is how the editor recognises
 * its own save instead of reporting it as someone else's change
 * (https://github.com/Rekenraam/rekenraam/pull/220 review).
 */
export function holdsEdit(rule: ImportRule, edit: ImportRuleEdit): boolean {
  const tags = new Set(edit.tag_ids);
  return (
    rule.name === edit.name &&
    rule.priority === edit.priority &&
    rule.enabled === edit.enabled &&
    rule.match_field === edit.match_field &&
    rule.contains_text === edit.contains_text &&
    rule.category_id === edit.category_id &&
    rule.payee_id === edit.payee_id &&
    rule.tag_ids.length === tags.size &&
    rule.tag_ids.every((id) => tags.has(id))
  );
}
