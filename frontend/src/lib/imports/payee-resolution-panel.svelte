<script lang="ts">
  import { createQueries, useQueryClient } from '@tanstack/svelte-query';
  import { onDestroy, tick } from 'svelte';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import Panel from '#lib/components/panel.svelte';
  import type { ImportResolution, ImportStagedRow } from '#lib/api/imports.ts';
  import {
    createPayee,
    getPayee,
    importPayeeLookupQueryKey,
    payeesQueryKey,
    suggestPayeesBatch,
    type PayeeResponse
  } from '#lib/api/payees.ts';
  import { m } from '#lib/paraglide/messages.js';
  import PayeeSearchField from '#lib/payees/payee-search-field.svelte';
  import { createPayeeNameBatcher, unknownImportPayeeGroups, type PayeeNameLookup } from './payee-resolution';

  let {
    rows,
    resolutions,
    csrfToken,
    disabled = false,
    onresolve,
    onpending
  }: {
    rows: ImportStagedRow[];
    resolutions: Map<number, ImportResolution>;
    csrfToken: string;
    /** The import screen's own work, such as a commit, holds every choice. */
    disabled?: boolean;
    onresolve: (rowIDs: number[], payee: { id: number; name: string }) => void;
    /**
     * Whether a payee choice is still being checked or created. The import
     * screen holds its commit until it settles, or the commit would save the
     * rows without the choice (PR 112 review).
     */
    onpending?: (pending: boolean) => void;
  } = $props();

  const queryClient = useQueryClient();
  // Each name is checked against every active payee on the server, in
  // batches (https://github.com/Rekenraam/rekenraam/issues/64). One query per
  // name keeps an answered name answered while other groups are resolved.
  const batcher = createPayeeNameBatcher((names) => suggestPayeesBatch(names));
  // Keyed by the normalized name; the lookup sends the name in its own case,
  // which the server normalizes (PR 112 review).
  const candidates = $derived(unknownImportPayeeGroups(rows, resolutions));
  const candidateKeys = $derived(candidates.map((group) => group.key));
  const lookups = createQueries(() => ({
    queries: candidates.map(({ key, lookupName }) => ({
      // Under the suggestions key, so a transaction save elsewhere reorders
      // them as it does the editor's (#182 review, round 3).
      queryKey: importPayeeLookupQueryKey(key),
      queryFn: () => batcher.load(lookupName),
      retry: false,
      staleTime: 30_000
    }))
  }));
  const lookupByKey = $derived.by(() => {
    const byKey = new Map<string, PayeeNameLookup>();
    candidateKeys.forEach((key, index) => {
      const lookup = lookups[index];
      if (!lookup) return;
      // A refetch keeps the last answer and still reports success, so only an
      // idle success is current (PR 112 review).
      const idle = lookup.fetchStatus === 'idle';
      if (lookup.isSuccess && idle) byKey.set(key, { status: 'ready', matches: lookup.data });
      else byKey.set(key, { status: lookup.isError && idle ? 'failed' : 'pending', matches: lookup.data });
    });
    return byKey;
  });
  const groups = $derived(
    unknownImportPayeeGroups(rows, resolutions, (key) => lookupByKey.get(key) ?? { status: 'pending' })
  );
  // A group with an earlier answer stays on screen while it is checked again,
  // so the owner can still link it; only a current answer offers Create.
  const shownGroups = $derived(groups.filter((group) => group.answered));
  const checking = $derived(groups.some((group) => group.status === 'pending'));
  const failed = $derived(groups.some((group) => group.status === 'failed'));

  let creatingKey = $state<string | null>(null);
  let linkingKey = $state<string | null>(null);
  let archivedChoice = $state<{ key: string; name: string } | null>(null);
  let mutationError = $state<unknown>(undefined);
  let resolvedAny = $state(false);
  // Once the owner has seen a group, the panel stays to report the outcome,
  // even when a refresh rather than a choice resolves the last group (a
  // Create answered 409, or saved under a lost response; PR 112 review).
  let shownAny = $state(false);
  $effect(() => {
    if (shownGroups.length > 0) shownAny = true;
  });

  // A group can leave while focus is inside it, by the owner's choice or by
  // a refresh. The group list records which group holds focus as focus moves;
  // when that group is gone and focus fell to the page, the status line takes
  // it (PR 112 review). A choice's own focus move, which picks the next group,
  // has already taken focus by then.
  let focusedGroupKey: string | null = null;
  let focusedGroupIndex = 0;
  function trackGroupFocus(event: FocusEvent) {
    focusedGroupKey = (event.target as Element).closest('[data-payee-group]')?.getAttribute('data-payee-group') ?? null;
    if (focusedGroupKey !== null) focusedGroupIndex = groupIndex(focusedGroupKey);
  }
  function trackGroupBlur(event: FocusEvent) {
    // Removal blurs with no next target; leaving for another control does not.
    const next = event.relatedTarget as Node | null;
    if (next && !(event.currentTarget as Element).contains(next)) focusedGroupKey = null;
  }
  $effect(() => {
    // Read the groups before any early return, so the effect always tracks
    // them; focusedGroupKey is a plain variable and tracks nothing.
    const keys = shownGroups.map((group) => group.key);
    const key = focusedGroupKey;
    if (key === null || keys.includes(key)) return;
    focusedGroupKey = null;
    const index = focusedGroupIndex;
    void tick().then(() => {
      const active = document.activeElement;
      // The group now in its place, or the status line once none is left: a
      // blank status line is no destination while a group still waits
      // (PR 112 review).
      if (!active || active === document.body || !active.isConnected) void focusAfterResolve(index);
    });
  });
  const busy = $derived(creatingKey !== null || linkingKey !== null);
  const locked = $derived(busy || disabled);

  $effect(() => {
    onpending?.(busy);
    return () => onpending?.(false);
  });

  // Each choice is numbered, and only the latest may link or release the
  // busy state; nothing awaits after a choice releases it. An earlier
  // choice's late answer once re-enabled the controls and then overwrote the
  // owner's later choice (PR 112 review).
  let latestChoice = 0;
  // A panel that leaves retires its choices: the screen's resolutions outlive
  // it, and a reopened batch gets a new panel whose choices must win
  // (PR 112 review).
  onDestroy(() => {
    latestChoice++;
  });

  function groupIndex(key: string): number {
    return shownGroups.findIndex((group) => group.key === key);
  }

  // A suggestion or search result may be older than the payee's last change,
  // and commit refuses an archived payee long after the choice. So a chosen
  // payee is read again first, and linked under its current name only while
  // it is active (PR 112 review).
  async function linkExisting(groupKey: string, rowIDs: number[], payee: { id: number }) {
    if (locked) return;
    const choice = ++latestChoice;
    linkingKey = groupKey;
    archivedChoice = null;
    mutationError = undefined;
    let current: PayeeResponse;
    try {
      current = await getPayee(payee.id);
    } catch (error) {
      if (choice !== latestChoice) return;
      mutationError = error;
      linkingKey = null;
      await focusGroupSearch(groupKey);
      return;
    }
    if (choice !== latestChoice) return;
    linkingKey = null;
    if (current.status !== 'active') {
      archivedChoice = { key: groupKey, name: current.name };
      await focusGroupSearch(groupKey);
      void queryClient.invalidateQueries({ queryKey: payeesQueryKey });
      return;
    }
    resolveWith(groupKey, rowIDs, current);
  }

  // The clicked result or suggestion may be gone or was disabled while the
  // choice was checked, and groups may have moved meanwhile, so the group is
  // found by its key; if it left, focus goes where it would after a
  // resolution (PR 112 review). The search field, unlike Create or a suggestion, stays
  // enabled while the lookups refresh, so it is the one target that can take
  // focus at once.
  async function focusGroupSearch(key: string) {
    await tick();
    const index = groupIndex(key);
    const target = index >= 0 ? document.getElementById(`import-payee-search-${index}`) : null;
    if (target) target.focus();
    else await focusAfterResolve(0);
  }

  function resolveWith(groupKey: string, rowIDs: number[], payee: { id: number; name: string }) {
    const index = groupIndex(groupKey);
    mutationError = undefined;
    resolvedAny = true;
    onresolve(rowIDs, payee);
    void focusAfterResolve(index);
  }

  // The resolved group's controls disappear with it, so focus moves to the
  // nearest group still shown: the one now at its position, or the last one
  // when one change removed several, possibly including those before it. With
  // no group left, the retry for a failed check, or the panel's status line,
  // which stays mounted while the panel shows, so focus survives a recheck
  // that starts or ends after the move (PR 112 review).
  async function focusAfterResolve(index: number) {
    await tick();
    const nearest = Math.min(Math.max(index, 0), shownGroups.length - 1);
    const target =
      (nearest >= 0 ? document.getElementById(`import-payee-${nearest}`) : null) ??
      document.getElementById('import-payees-retry') ??
      document.getElementById('import-payees-status');
    target?.focus();
  }

  // The status line holds focus only while it says something. A recheck that
  // fails hands focus to the Retry it brings; one that succeeds with names
  // still to review blanks the line, so focus moves to the first of them
  // (PR 112 review).
  const statusBlank = $derived(!checking && groups.length > 0);
  $effect(() => {
    const hasFailed = failed;
    const blank = statusBlank;
    const waiting = shownGroups.length > 0;
    if (!hasFailed && !(blank && waiting)) return;
    void tick().then(() => {
      if (document.activeElement?.id !== 'import-payees-status') return;
      if (hasFailed) document.getElementById('import-payees-retry')?.focus();
      else void focusAfterResolve(0);
    });
  });

  function retryFailed() {
    // Retry leaves once the check succeeds; the status line reports it.
    if (document.activeElement?.id === 'import-payees-retry') document.getElementById('import-payees-status')?.focus();
    candidateKeys.forEach((key, index) => {
      if (lookupByKey.get(key)?.status === 'failed') void lookups[index]?.refetch();
    });
  }

  async function createAndResolve(groupKey: string, name: string, rowIDs: number[]) {
    if (!csrfToken || locked) return;
    const choice = ++latestChoice;
    creatingKey = groupKey;
    mutationError = undefined;
    // The payee lookups are shared beyond this panel, so they refresh after
    // every create that may have written, even one this panel no longer owns
    // (a reopened batch offered Create again and got 409; PR 112 review). A
    // failed create refreshes too: a lost response may still have saved it.
    const refreshLookups = () => void queryClient.invalidateQueries({ queryKey: payeesQueryKey });
    let created: PayeeResponse;
    try {
      created = await createPayee({ name }, csrfToken);
    } catch (error) {
      refreshLookups();
      if (choice !== latestChoice) return;
      mutationError = error;
      creatingKey = null;
      // The refresh above disables Create until it lands (PR 112 review).
      await focusGroupSearch(groupKey);
      return;
    }
    if (choice !== latestChoice) {
      refreshLookups();
      return;
    }
    creatingKey = null;
    resolveWith(groupKey, rowIDs, created);
    // Once the resolved group has left, so its name is not asked again.
    await tick();
    refreshLookups();
  }
</script>

{#if groups.length > 0 || resolvedAny || shownAny}
  <Panel>
    <h2 class="text-sm font-semibold text-foreground">{m.import_payees_title()}</h2>
    {#if groups.length > 0}
      <p class="mt-2 max-w-3xl text-sm leading-6 text-muted">{m.import_payees_copy()}</p>
    {/if}

    <p
      id="import-payees-status"
      tabindex="-1"
      role="status"
      class={['text-sm text-muted focus:outline-none focus-visible:ring-2 focus-visible:ring-foreground', { 'mt-4': checking || groups.length === 0 }]}
    >{#if checking}{m.import_payees_loading()}{:else if groups.length === 0}{m.import_payees_all_resolved()}{/if}</p>
    {#if failed}
      <div class="mt-4 rounded-(--radius-control) border border-danger/25 bg-danger-soft p-4" role="alert">
        <p class="text-sm font-semibold text-foreground">{m.import_payees_error_title()}</p>
        <p class="mt-1 text-sm text-danger">{m.import_payees_error_copy()}</p>
        <button
          id="import-payees-retry"
          type="button"
          class="mt-3 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-medium text-foreground transition hover:bg-control-hover"
          onclick={retryFailed}
        >
          {m.import_payees_retry()}
        </button>
      </div>
    {/if}
    {#if shownGroups.length > 0}
      <div class="mt-4 space-y-3" onfocusin={trackGroupFocus} onfocusout={trackGroupBlur}>
        {#each shownGroups as group, index (group.key)}
          <section data-payee-group={group.key} class="rounded-(--radius-control) border border-border bg-surface-strong p-4" aria-labelledby={`import-payee-${index}`}>
            <div class="flex flex-wrap items-baseline justify-between gap-2">
              <h3 id={`import-payee-${index}`} tabindex="-1" class="font-semibold text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-foreground">{group.name}</h3>
              <span class="text-xs text-muted">{m.import_payees_row_count({ count: group.rowIDs.length })}</span>
            </div>

            {#if group.needsPayeeID}
              <p class="mt-2 text-sm text-muted">{m.import_payees_needs_payee()}</p>
            {/if}
            {#if group.suggestions.length > 0}
              <div class="mt-3">
                <p class="text-xs font-medium text-muted">{m.import_payees_suggestions()}</p>
                <div class="mt-2 flex flex-wrap gap-2">
                  {#each group.suggestions as suggestion (suggestion.id)}
                    <button
                      type="button"
                      class="rounded-(--radius-control) border border-border bg-control px-3 py-1.5 text-sm font-medium text-foreground transition-colors hover:bg-control-hover disabled:cursor-not-allowed disabled:opacity-60"
                      disabled={group.status !== 'ready' || locked}
                      onclick={() => linkExisting(group.key, group.rowIDs, suggestion)}
                    >
                      {suggestion.name}
                    </button>
                  {/each}
                </div>
              </div>
            {/if}

            <div class="mt-3 flex flex-wrap items-start gap-2">
              <div class="min-w-56 flex-1">
                <PayeeSearchField
                  id={`import-payee-search-${index}`}
                  label={m.import_payees_existing_label()}
                  disabled={locked}
                  onselect={(payee) => linkExisting(group.key, group.rowIDs, payee)}
                />
              </div>
              {#if group.createName}
                {const createName = $derived(group.createName)}
                <button
                  type="button"
                  class="mt-5 rounded-(--radius-control) bg-accent px-3 py-2 text-sm font-semibold text-accent-foreground transition-colors hover:opacity-95 disabled:cursor-not-allowed disabled:opacity-60"
                  disabled={locked || !csrfToken || group.status !== 'ready'}
                  onclick={() => createAndResolve(group.key, createName, group.rowIDs)}
                >
                  {creatingKey === group.key ? m.import_payees_creating() : m.import_payees_create({ name: createName })}
                </button>
              {/if}
            </div>
            {#if archivedChoice?.key === group.key}
              <p class="mt-2 text-sm text-danger" role="alert">{m.import_payees_choice_archived({ name: archivedChoice.name })}</p>
            {/if}
          </section>
        {/each}
      </div>
    {/if}

    <div class="mt-4">
      <APIFormError error={mutationError} id="import-payee-error" />
    </div>
  </Panel>
{/if}
