<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { tick, untrack } from 'svelte';
  import Plus from '@lucide/svelte/icons/plus';
  import CircleExclamationPoint from '@lucide/svelte/icons/circle-exclamation-point';
  import Panel from '#lib/components/panel.svelte';
  import StatusBadge from '#lib/components/status-badge.svelte';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import { APIClientError } from '#lib/api/client.ts';
  import { categoriesQueryOptions } from '#lib/api/categories.ts';
  import PayeeSearchField from '#lib/payees/payee-search-field.svelte';
  import { tagsQueryOptions } from '#lib/api/tags.ts';
  import {
    createImportRule,
    deleteImportRule,
    importRulesQueryKey,
    importRulesQueryOptions,
    listImportRules,
    updateImportRule,
    type ImportRule
  } from '#lib/api/import-rules.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import {
    categoryChoices,
    retiredTargets,
    ruleCategory,
    rulePayee,
    ruleSkipped,
    ruleTags,
    tagChoices,
    targetLabel
  } from '#lib/imports/import-rule-targets.ts';
  import { holdsEdit, type ImportRuleEdit } from '#lib/imports/import-rule-edit.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';

  let { csrfToken }: { csrfToken: string } = $props();
  const queryClient = useQueryClient();
  const rulesQuery = createQuery(() => importRulesQueryOptions());
  const categoriesQuery = createQuery(() => categoriesQueryOptions());
  const tagsQuery = createQuery(() => tagsQueryOptions());
  const categories = $derived(categoriesQuery.data?.categories ?? []);
  const tags = $derived(tagsQuery.data?.tags ?? []);

  let showForm = $state(false);
  let editingID = $state<number | null>(null);
  // The rule as read when editing began. Its updated_at goes with a save, so
  // the fields and the version always come from the same read
  // (https://github.com/Rekenraam/rekenraam/issues/117). Its targets are named and stated by
  // ID, so a retired one the catalogs no longer list stays visible, kept and
  // removable (https://github.com/Rekenraam/rekenraam/issues/74).
  let editingRule = $state.raw<ImportRule | null>(null);
  let name = $state('');
  let priority = $state(100);
  let enabled = $state(true);
  let matchField = $state<'payee' | 'description'>('payee');
  let containsText = $state('');
  let categoryID = $state('');
  let payeeID = $state('');
  // The chosen payee's name; the rule's own payee_name when editing, since
  // the payee may be past any list the page could load
  // (https://github.com/Rekenraam/rekenraam/issues/64).
  let payeeName = $state('');
  // Choosing or clearing the payee swaps the control that had focus for
  // another; this names the control that takes focus when it appears
  // (PR 112 review). Opening a form sets none.
  let payeeFocus = $state<'chosen' | 'search' | null>(null);
  let tagIDs = $state<number[]>([]);
  let saving = $state(false);
  let deletingID = $state<number | null>(null);
  let confirmDeleteID = $state<number | null>(null);
  let mutationError = $state<unknown>(undefined);
  let savedMessage = $state('');
  // Why the last save of an edit was refused: the rule changed, or was
  // deleted, after this form read it.
  let staleEdit = $state<'changed' | 'deleted' | null>(null);
  let loadingCurrent = $state(false);
  let nameField = $state<HTMLInputElement>();
  let cancelButton = $state<HTMLButtonElement>();
  let addButton = $state<HTMLButtonElement>();
  // Saves of this edit that got no definite answer. The server may have
  // applied one, which makes the version this form holds an old one.
  let unanswered: ImportRuleEdit[] = [];

  const heldCategory = $derived(editingRule ? ruleCategory(editingRule) : undefined);
  const heldPayee = $derived(editingRule ? rulePayee(editingRule) : undefined);
  const heldTags = $derived(editingRule ? ruleTags(editingRule) : []);
  const categoryOptions = $derived(categoryChoices(categories, heldCategory));
  const tagOptions = $derived(tagChoices(tags, heldTags));
  const keepsHeldPayee = $derived(!!heldPayee && payeeID === String(heldPayee.id));
  // Retired targets still selected in the form: imports keep skipping the
  // rule until each one is removed or replaced.
  const selectedRetired = $derived(
    (!!heldCategory && heldCategory.state !== 'active' && categoryID === String(heldCategory.id)) ||
      (keepsHeldPayee && heldPayee?.state !== 'active') ||
      heldTags.some((tag) => tag.state !== 'active' && tagIDs.includes(tag.id))
  );
  const targetsReady = $derived(!categoriesQuery.isLoading && !tagsQuery.isLoading);
  // The form belongs to one rule until its request is answered.
  const busy = $derived(saving || loadingCurrent);
  const valid = $derived(!!name.trim() && !!containsText.trim() && (!!categoryID || !!payeeID || tagIDs.length > 0));

  function resetForm() {
    unanswered = [];
    showForm = false;
    editingID = null;
    editingRule = null;
    name = '';
    priority = 100;
    enabled = true;
    matchField = 'payee';
    containsText = '';
    categoryID = '';
    payeeID = '';
    payeeName = '';
    payeeFocus = null;
    tagIDs = [];
    mutationError = undefined;
    staleEdit = null;
  }

  function beginCreate() {
    resetForm();
    showForm = true;
    savedMessage = '';
  }

  function beginEdit(rule: ImportRule) {
    unanswered = [];
    showForm = true;
    editingID = rule.id;
    editingRule = rule;
    name = rule.name;
    priority = rule.priority;
    enabled = rule.enabled;
    matchField = rule.match_field;
    containsText = rule.contains_text;
    categoryID = rule.category_id ? String(rule.category_id) : '';
    payeeID = rule.payee_id ? String(rule.payee_id) : '';
    payeeName = rule.payee_name ?? '';
    payeeFocus = null;
    tagIDs = [...rule.tag_ids];
    mutationError = undefined;
    staleEdit = null;
    savedMessage = '';
  }

  function toggleTag(tagID: number) {
    tagIDs = tagIDs.includes(tagID) ? tagIDs.filter((id) => id !== tagID) : [...tagIDs, tagID];
  }

  /** Puts a rule the server answered with into the list, then refreshes it. */
  function showRules(change: (rules: ImportRule[]) => ImportRule[]) {
    queryClient.setQueryData(importRulesQueryOptions().queryKey, (data: { rules: ImportRule[] } | undefined) =>
      data && { ...data, rules: change(data.rules).toSorted((a, b) => a.priority - b.priority || a.id - b.id) }
    );
    // Not awaited: a refresh waits for as long as the browser is offline.
    void refreshReads(queryClient, importRulesQueryKey);
  }

  /**
   * The rule as stored now, or undefined once deleted. A request of its own:
   * `fetchQuery` waits while offline instead of failing, and a refresh
   * elsewhere can cancel it and answer with the older cached copy. A new rule
   * can take a deleted one's ID, so created_at must match as well.
   */
  async function readStoredRule({ id, created_at }: ImportRule): Promise<ImportRule | undefined> {
    const { rules } = await listImportRules();
    showRules(() => rules);
    return rules.find((rule) => rule.id === id && rule.created_at === created_at);
  }

  async function updateRule(rule: ImportRule, edit: ImportRuleEdit) {
    const send = async (expected: string) => {
      const saved = await updateImportRule(rule.id, {
        ...edit, clear_category: !edit.category_id, clear_payee: !edit.payee_id, expected_updated_at: expected
      }, csrfToken);
      showRules((rules) => rules.map((other) => (other.id === saved.id ? saved : other)));
    };
    try {
      await send(rule.updated_at);
    } catch (error) {
      if (!(error instanceof APIClientError) || error.code !== 'CONFLICT' || unanswered.length === 0) throw error;
      // The change may be this form's own earlier save, whose response was
      // lost. Then nothing of anyone else's is replaced by going on from it.
      const stored = await readStoredRule(rule);
      if (stored && holdsEdit(stored, edit)) return;
      if (!stored || !unanswered.some((earlier) => holdsEdit(stored, earlier))) throw error;
      await send(stored.updated_at);
    }
  }

  async function saveRule() {
    if (!valid) return;
    saving = true;
    mutationError = undefined;
    staleEdit = null;
    const edit: ImportRuleEdit = {
      name: name.trim(), priority, enabled, match_field: matchField, contains_text: containsText.trim(),
      tag_ids: [...tagIDs], ...(categoryID ? { category_id: Number(categoryID) } : {}),
      ...(payeeID ? { payee_id: Number(payeeID) } : {})
    };
    try {
      if (editingRule) {
        await updateRule(editingRule, edit);
      } else {
        const created = await createImportRule(edit, csrfToken);
        // A refresh that ran before this answer arrived may already list it.
        showRules((rules) => [...rules.filter((rule) => rule.id !== created.id), created]);
      }
      resetForm();
      savedMessage = m.import_rules_saved();
    } catch (error) {
      const failure = error instanceof APIClientError ? error : undefined;
      if (editingRule && (failure?.code === 'CONFLICT' || failure?.code === 'NOT_FOUND')) {
        staleEdit = failure.code === 'CONFLICT' ? 'changed' : 'deleted';
      } else {
        mutationError = error;
        if (editingRule && (!failure || failure.status === 0 || failure.status >= 500)) unanswered.push(edit);
      }
      // The list beside the form shows what is stored now.
      void refreshReads(queryClient, importRulesQueryKey);
    } finally {
      saving = false;
    }
  }

  /** Restarts the edit from the stored rule, replacing what the form holds. */
  async function loadCurrentRule() {
    if (!editingRule || loadingCurrent) return;
    loadingCurrent = true;
    mutationError = undefined;
    try {
      const current = await readStoredRule(editingRule);
      if (current) beginEdit(current);
      else staleEdit = 'deleted';
    } catch (error) {
      mutationError = error;
      return;
    } finally {
      loadingCurrent = false;
    }
    // The button that had focus is gone; Cancel is what is left to do for a
    // deleted rule, and can take focus only once it is enabled again.
    await tick();
    (staleEdit === 'deleted' ? cancelButton : nameField)?.focus();
  }

  async function removeRule(ruleID: number) {
    deletingID = ruleID;
    mutationError = undefined;
    try {
      await deleteImportRule(ruleID, csrfToken);
      showRules((rules) => rules.filter((rule) => rule.id !== ruleID));
      confirmDeleteID = null;
      savedMessage = m.import_rules_deleted();
    } catch (error) {
      mutationError = error;
    } finally {
      deletingID = null;
    }
  }

  async function retryRules() {
    const { isSuccess } = await rulesQuery.refetch();
    if (!isSuccess) return;
    await tick();
    // The Retry button that had focus is gone.
    if (document.activeElement === document.body) addButton?.focus();
  }

  function actionSummary(rule: ImportRule): string {
    const actions: string[] = [];
    const category = ruleCategory(rule);
    if (category) actions.push(m.import_rules_action_category({ name: targetLabel(category) }));
    const payee = rulePayee(rule);
    if (payee) actions.push(m.import_rules_action_payee({ name: targetLabel(payee) }));
    const ruleTagList = ruleTags(rule);
    if (ruleTagList.length) actions.push(m.import_rules_action_tags({ names: listNames(ruleTagList.map(targetLabel)) }));
    return actions.join(' · ');
  }

  function listNames(names: string[]): string {
    return new Intl.ListFormat(getLocale(), { style: 'short', type: 'unit' }).format(names);
  }
</script>

<Panel>
  <div class="flex flex-wrap items-start justify-between gap-4">
    <div>
      <p class="text-sm font-semibold text-foreground">{m.import_rules_title()}</p>
      <p class="mt-1 text-sm text-muted">{m.import_rules_copy()}</p>
    </div>
    <button type="button" class="inline-flex items-center gap-1.5 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-medium text-foreground hover:bg-control-hover disabled:opacity-60" disabled={busy} bind:this={addButton} onclick={beginCreate}>
      <Plus size={14} aria-hidden="true" /> {m.import_rules_add()}
    </button>
  </div>

  {#if rulesQuery.isError}
    <!-- Rules already loaded stay listed below: a failed refresh does not
         remove them, it only means they may be out of date. -->
    <div role="alert" class="mt-4 flex flex-wrap items-center gap-3 text-sm text-warning">
      <p>{rulesQuery.data ? m.import_rules_refresh_error() : m.import_rules_error()}</p>
      <button type="button" class="font-semibold underline" aria-busy={rulesQuery.isFetching} onclick={retryRules}>{m.import_retry()}</button>
    </div>
  {/if}
  {#if rulesQuery.isPending}
    <p class="mt-4 text-sm text-muted">{m.import_rules_loading()}</p>
  {:else if rulesQuery.data?.rules.length === 0}
    {#if !showForm}<p class="mt-4 text-sm text-muted">{m.import_rules_empty()}</p>{/if}
  {:else if rulesQuery.data}
    <ul class="mt-4 space-y-2">
      {#each rulesQuery.data?.rules ?? [] as rule (rule.id)}
        <li class="rounded-(--radius-control) border border-border p-3">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class={['min-w-0', { 'opacity-60': !rule.enabled }]}>
              <p class="flex flex-wrap items-center gap-2 text-sm font-semibold text-foreground">
                <span class="wrap-anywhere">{rule.name}</span>
                {#if !rule.enabled}<StatusBadge>{m.import_rules_disabled()}</StatusBadge>{/if}
              </p>
              <p class="mt-1 text-xs text-muted wrap-anywhere">{m.import_rules_match_summary({ priority: rule.priority, field: rule.match_field === 'payee' ? m.import_rules_field_payee() : m.import_rules_field_description(), text: rule.contains_text })}</p>
              <p class="mt-1 text-xs text-muted wrap-anywhere">{actionSummary(rule)}</p>
            </div>
            <div class="flex items-center gap-2">
              <button type="button" class="text-sm text-muted hover:text-foreground disabled:opacity-60" disabled={busy} onclick={() => beginEdit(rule)}>{m.import_rules_edit()}</button>
              {#if confirmDeleteID === rule.id}
                <button type="button" class="text-sm text-muted hover:text-foreground" onclick={() => { confirmDeleteID = null; }}>{m.import_rules_cancel()}</button>
                <button type="button" class="text-sm font-semibold text-warning disabled:opacity-60" disabled={deletingID === rule.id} onclick={() => removeRule(rule.id)}>{m.import_rules_delete_confirm()}</button>
              {:else}
                <button type="button" class="text-sm text-muted hover:text-warning" onclick={() => { confirmDeleteID = rule.id; savedMessage = ''; }}>{m.import_rules_delete()}</button>
              {/if}
            </div>
          </div>
          {#if ruleSkipped(rule)}
            <p class="mt-2 flex items-start gap-1.5 text-xs text-warning">
              <CircleExclamationPoint size={14} class="mt-px shrink-0" aria-hidden="true" />
              <span class="wrap-anywhere">{m.import_rules_skipped({ targets: listNames(retiredTargets(rule).map((target) => target.name)) })}</span>
            </p>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}

  {#if showForm}
    <fieldset class="mt-4 space-y-4 rounded-(--radius-control) border border-border p-4">
      <legend class="px-1 text-sm font-semibold text-foreground">{editingID ? m.import_rules_edit_title() : m.import_rules_add_title()}</legend>
      <div class="grid gap-4 sm:grid-cols-2">
        <label class="flex flex-col gap-1.5 text-xs font-medium text-muted">{m.import_rules_name()}<input class="rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" bind:value={name} bind:this={nameField} /></label>
        <label class="flex flex-col gap-1.5 text-xs font-medium text-muted">{m.import_rules_priority()}<input type="number" min="0" max="1000000" class="rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" bind:value={priority} /></label>
        <label class="flex flex-col gap-1.5 text-xs font-medium text-muted">{m.import_rules_field()}<select class="rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" bind:value={matchField}><option value="payee">{m.import_rules_field_payee()}</option><option value="description">{m.import_rules_field_description()}</option></select></label>
        <label class="flex flex-col gap-1.5 text-xs font-medium text-muted">{m.import_rules_contains()}<input class="rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" bind:value={containsText} /></label>
        <label class="flex flex-col gap-1.5 text-xs font-medium text-muted">{m.import_rules_category()}<select class="rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" bind:value={categoryID}><option value="">{m.import_rules_no_action()}</option>{#each categoryOptions as option (option.id)}<option value={String(option.id)}>{option.label}</option>{/each}</select></label>
        {#if payeeID}
          <div class="flex flex-col gap-1.5 text-xs font-medium text-muted">
            <span id="import-rule-payee-label">{m.import_rules_payee()}</span>
            <div class="flex min-h-10 items-center gap-2" aria-labelledby="import-rule-payee-label" role="group">
              <span class="min-w-0 text-sm text-foreground wrap-anywhere">{keepsHeldPayee && heldPayee ? targetLabel(heldPayee) : payeeName || `#${payeeID}`}</span>
              <button type="button" class="shrink-0 text-sm text-accent underline" onclick={() => { payeeID = ''; payeeName = ''; payeeFocus = 'search'; }} {@attach (node) => { if (untrack(() => payeeFocus) === 'chosen') node.focus(); }}>{m.import_rules_payee_clear()}</button>
            </div>
          </div>
        {:else}
          <PayeeSearchField id="import-rule-payee" label={m.import_rules_payee()} focusOnMount={payeeFocus === 'search'} onselect={(payee) => { payeeID = String(payee.id); payeeName = payee.name; payeeFocus = 'chosen'; }} />
        {/if}
      </div>
      <fieldset>
        <legend class="text-xs font-medium text-muted">{m.import_rules_tags()}</legend>
        <div class="mt-2 flex flex-wrap gap-3">{#each tagOptions as option (option.id)}<label class="flex items-center gap-1.5 text-sm text-foreground wrap-anywhere"><input type="checkbox" checked={tagIDs.includes(option.id)} onchange={() => toggleTag(option.id)} />{option.label}</label>{/each}</div>
      </fieldset>
      <label class="flex items-center gap-2 text-sm text-foreground"><input type="checkbox" bind:checked={enabled} />{m.import_rules_enabled()}</label>
      {#if selectedRetired}<p class="flex items-start gap-1.5 text-xs text-warning"><CircleExclamationPoint size={14} class="mt-px shrink-0" aria-hidden="true" /><span>{m.import_rules_repair_hint()}</span></p>{/if}
      {#if !valid}<p class="text-xs text-muted">{m.import_rules_action_required()}</p>{/if}
      {#if staleEdit}
        <div role="alert" class="space-y-2 rounded-(--radius-control) border border-border p-3 text-sm text-foreground">
          <p>{staleEdit === 'changed' ? m.import_rules_changed() : m.import_rules_deleted_elsewhere()}</p>
          {#if staleEdit === 'changed'}
            <button type="button" class="text-sm font-semibold text-accent underline" aria-busy={loadingCurrent} onclick={loadCurrentRule}>{loadingCurrent ? m.import_rules_loading_current() : m.import_rules_load_current()}</button>
          {/if}
        </div>
      {/if}
      <APIFormError error={mutationError} id="import-rule-error" />
      <div class="flex gap-3">
        <button type="button" class="rounded-(--radius-control) bg-accent px-3 py-2 text-sm font-semibold text-accent-foreground disabled:opacity-60" disabled={!valid || busy || !targetsReady} onclick={saveRule}>{saving ? m.import_rules_saving() : m.import_rules_save()}</button>
        <button type="button" class="text-sm text-muted hover:text-foreground disabled:opacity-60" disabled={busy} bind:this={cancelButton} onclick={resetForm}>{m.import_rules_cancel()}</button>
      </div>
    </fieldset>
  {/if}
  {#if savedMessage}<p class="mt-3 text-sm text-muted" role="status">{savedMessage}</p>{/if}
  {#if mutationError && !showForm}<div class="mt-3"><APIFormError error={mutationError} id="import-rule-list-error" /></div>{/if}
</Panel>
