import type { CategoryResponse } from '#lib/api/categories.ts';
import type { ImportRule } from '#lib/api/import-rules.ts';
import type { TagResponse } from '#lib/api/tags.ts';
import { builtinCategoryLabel, categoryOptionLabel } from '#lib/categories/category-labels.ts';
import { m } from '#lib/paraglide/messages.js';

// An import rule names its targets by ID, with each target's state, so the
// rules screen shows a retired target the active-choice catalogs no longer
// list (https://github.com/Rekenraam/rekenraam/issues/74, validate-and-ship
// item 87).

export type TargetState = ImportRule['tags'][number]['state'];

export type RuleTarget = {
  kind: 'category' | 'payee' | 'tag';
  id: number;
  name: string;
  state: TargetState;
};

export type TargetChoice = { id: number; label: string; state: TargetState };

export function ruleCategoryName(rule: Pick<ImportRule, 'category_id' | 'category_name' | 'category_code' | 'category_builtin_key'>): string {
  const own = rule.category_name?.trim();
  if (own) return own;
  if (rule.category_builtin_key) return builtinCategoryLabel(rule.category_builtin_key);
  return rule.category_code?.trim() || m.categories_unnamed_category({ id: rule.category_id ?? 0 });
}

export function ruleCategory(rule: ImportRule): RuleTarget | undefined {
  if (!rule.category_id) return undefined;
  return { kind: 'category', id: rule.category_id, name: ruleCategoryName(rule), state: rule.category_state ?? 'active' };
}

/**
 * A payee has no archive (https://github.com/Rekenraam/rekenraam/issues/185).
 * The rule omits its name while it has no version in effect on the owner's
 * day, and imports skip the rule until it does.
 */
export function rulePayee(rule: ImportRule): RuleTarget | undefined {
  if (!rule.payee_id) return undefined;
  return { kind: 'payee', id: rule.payee_id, name: rule.payee_name ?? `#${rule.payee_id}`, state: rule.payee_name === undefined ? 'unavailable' : 'active' };
}

export function ruleTags(rule: ImportRule): RuleTarget[] {
  return rule.tags.map((tag) => ({ kind: 'tag', id: tag.id, name: tag.name, state: tag.state }));
}

/** Targets that keep an enabled rule from being applied. */
export function retiredTargets(rule: ImportRule): RuleTarget[] {
  return [ruleCategory(rule), rulePayee(rule), ...ruleTags(rule)]
    .filter((target): target is RuleTarget => !!target && target.state !== 'active');
}

/** An enabled rule that imports skip; a disabled rule is never "skipped". */
export function ruleSkipped(rule: ImportRule): boolean {
  return rule.enabled && !rule.applicable;
}

/** A target's name, marked when it can no longer be assigned. */
export function targetLabel(target: { name: string; state: TargetState }): string {
  switch (target.state) {
    case 'active':
      return target.name;
    case 'archived':
      return m.import_rules_target_archived({ name: target.name });
    case 'unavailable':
      return m.import_rules_target_unavailable({ name: target.name });
  }
}

/**
 * Choices for a rule's category: every active category that takes postings,
 * plus the rule's own category when it is retired or missing from the
 * catalog. The rule's state wins over a cached catalog that still lists its
 * category as active, so a retired category is offered only to the rule
 * that already has it.
 */
export function categoryChoices(catalog: readonly CategoryResponse[], held: RuleTarget | undefined): TargetChoice[] {
  const eligible = catalog
    .filter((category) => category.status === 'active' && category.allows_postings)
    .map((category, _, offered) => ({ id: category.id, label: categoryOptionLabel(category, offered, catalog), state: 'active' as const }));
  return withHeld(eligible, held ? [held] : []);
}

/** Choices for a rule's tags: active tags, plus the rule's own tags as it holds them. */
export function tagChoices(catalog: readonly TagResponse[], held: readonly RuleTarget[]): TargetChoice[] {
  const eligible = catalog
    .filter((tag) => tag.status === 'active')
    .map((tag) => ({ id: tag.id, label: tag.name, state: 'active' as const }));
  return withHeld(eligible, held);
}

// A held target the catalog lists as eligible keeps its place; one that is
// retired, or that the catalog lacks, comes first under its own label.
function withHeld(eligible: TargetChoice[], held: readonly RuleTarget[]): TargetChoice[] {
  const listed = new Set(eligible.map((choice) => choice.id));
  const retired = held.filter((target) => target.state !== 'active' || !listed.has(target.id));
  const retiredIDs = new Set(retired.map((target) => target.id));
  return [
    ...retired.map((target) => ({ id: target.id, label: targetLabel(target), state: target.state })),
    ...eligible.filter((choice) => !retiredIDs.has(choice.id))
  ];
}
