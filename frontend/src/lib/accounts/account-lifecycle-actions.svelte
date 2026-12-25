<script lang="ts">
  import { goto } from '$app/navigation';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { m } from '#lib/paraglide/messages.js';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import {
    accountsQueryKey,
    accountsQueryOptions,
    changeAccountLifecycle,
    deleteAccount,
    getAccount,
    type AccountResponse
  } from '#lib/api/accounts.ts';
  import { ledgerQueryKey } from '#lib/api/ledger.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import { authSessionQueryOptions } from '#lib/api/auth.ts';
  import { accountDisplayName, accountLabelWithStatus, accountStatusLabel } from './account-labels.ts';
  import { accountLifecycleCommands, isAccountVersionStale, type AccountLifecycleAction } from './account-version.ts';
  import { childDependents, noDependents } from './dependents.ts';

  // Lifecycle actions on an account's own register (#567 review). Every
  // account the Ledger index manages has them here: accounts it folds into a
  // brokerage row or lists apart have no tree row, and a closed or archived
  // top-level account is reopened or restored here. The child rules are the
  // index's own (dependents.ts), read from the same full catalog the index
  // counts, archived accounts included; the server still keeps every rule it
  // owns, and its refusals are shown.
  let { account, csrfToken, afterDelete }: { account: AccountResponse; csrfToken: string | undefined; afterDelete: string } = $props();

  const queryClient = useQueryClient();
  // The catalog is read only once the owner opens the actions.
  let open = $state(false);
  const catalogQuery = createQuery(() => ({ ...accountsQueryOptions(true, false), enabled: open }));
  const dependents = $derived(catalogQuery.data ? (childDependents(catalogQuery.data.accounts).get(account.id) ?? noDependents) : undefined);
  // Until the catalog is read, actions with a child rule wait for it.
  const blocked = $derived({
    close: !dependents || dependents.active > 0,
    archive: !dependents || dependents.unarchived > 0,
    delete: !dependents || dependents.all > 0
  });
  const childrenBlock = $derived(!!dependents && dependents.all > 0);
  // The direct children that hold an action back, each linking to its own
  // register: a child the index folds into an ordinary row (a holding under
  // a cash account) is reachable from here even when it is archived.
  const children = $derived(
    (catalogQuery.data?.accounts ?? [])
      .filter((child) => child.parent_account_id === account.id)
      .sort((a, b) => accountDisplayName(a).localeCompare(accountDisplayName(b)))
  );
  let pending = $state('');
  let error = $state<unknown>(undefined);
  // An optional date for close, reopen, archive and restore; empty means
  // today. An entry dated before today can need its account reopened or
  // restored from that day (Rekenraam/rekenraam#78), and the date stays filled
  // between actions, so a restore and then a reopen carry the same day.
  let effectiveDate = $state('');
  const session = createQuery(() => ({ ...authSessionQueryOptions(), enabled: open }));
  const ownerToday = $derived(session.data?.authenticated ? session.data.owner_today : undefined);
  const name = $derived(accountDisplayName(account));
  const button = 'inline-flex min-h-11 items-center rounded-(--radius-control) border border-border bg-control px-3 text-sm font-semibold text-foreground transition hover:bg-control-hover disabled:cursor-not-allowed disabled:opacity-60';

  const sendLifecycle = accountLifecycleCommands({ send: changeAccountLifecycle, read: getAccount });

  async function refresh() {
    await Promise.all([
      refreshReads(queryClient, accountsQueryKey),
      refreshReads(queryClient, ledgerQueryKey)
    ]);
  }

  async function run(key: string, action: (token: string) => Promise<unknown>, deleted = false) {
    if (!csrfToken || pending) return;
    pending = key;
    error = undefined;
    try {
      await action(csrfToken);
      await refresh();
      if (deleted) await goto(afterDelete);
    } catch (err) {
      error = err;
      // Show the account as it is now before it can be acted on again.
      if (isAccountVersionStale(err)) await refresh();
    } finally {
      pending = '';
    }
  }

  /** Sends the command for the account as shown here, on the chosen date. */
  function change(action: AccountLifecycleAction) {
    void run(action, (token) => sendLifecycle(account, action, token, effectiveDate || undefined));
  }

  function remove() {
    if (!confirm(m.accounts_delete_confirm({ name }))) return;
    void run('delete', token => deleteAccount(account.id, token), true);
  }
</script>

<!-- Collapsed by default: the register is for transactions, and close or
     delete should never sit beside them one tap away. -->
<section aria-label={m.ledger_account_actions()}>
  <details bind:open>
  <summary class="inline-flex min-h-11 cursor-pointer items-center gap-2 text-sm font-semibold text-foreground">
    {m.ledger_account_actions()}
    <span class="font-normal text-muted">{m.ledger_account_status({ status: accountStatusLabel(account.status) })}</span>
  </summary>
  <div class="mt-2 space-y-2">
  <label class="block max-w-xs space-y-1 text-sm">
    <span class="font-medium text-foreground">{m.reference_lifecycle_date()}</span>
    <input type="date" bind:value={effectiveDate} max={ownerToday} disabled={!!pending} aria-describedby="account-lifecycle-date-help"
      class="min-h-11 w-full rounded-(--radius-control) border border-border bg-control px-3 text-sm text-foreground focus:border-accent" />
    <span id="account-lifecycle-date-help" class="block text-muted">{m.reference_lifecycle_date_help()}</span>
  </label>
  <div class="flex flex-wrap gap-2">
    {#if account.status === 'active'}
      <button type="button" class={button} disabled={!!pending || !csrfToken || blocked.close} onclick={() => change('close')}>{m.accounts_action_close({ name })}</button>
    {:else if account.status === 'closed'}
      <button type="button" class={button} disabled={!!pending || !csrfToken} onclick={() => change('reopen')}>{m.ledger_account_reopen({ name })}</button>
      <button type="button" class={button} disabled={!!pending || !csrfToken || blocked.archive} onclick={() => change('archive')}>{m.accounts_action_archive({ name })}</button>
    {:else}
      <button type="button" class={button} disabled={!!pending || !csrfToken} onclick={() => change('restore')}>{m.ledger_account_restore({ name })}</button>
    {/if}
    <button type="button" class="inline-flex min-h-11 items-center rounded-(--radius-control) border border-danger/30 bg-danger-soft px-3 text-sm font-semibold text-danger transition hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-60" disabled={!!pending || !csrfToken || blocked.delete} onclick={remove}>{m.accounts_action_delete({ name })}</button>
  </div>
  {#if childrenBlock}
    <p class="text-sm text-muted">{m.ledger_account_children_block()}</p>
    <ul class="flex flex-wrap gap-x-3" aria-label={m.ledger_account_children()}>
      {#each children as child (child.id)}
        <li><a class="inline-flex min-h-11 items-center text-sm font-semibold underline" href={`/app/ledger/accounts/${child.id}/register`}>{accountLabelWithStatus(child)}</a></li>
      {/each}
    </ul>
  {/if}
  {#if catalogQuery.isError}<APIFormError error={catalogQuery.error} />{/if}
  </div>
  </details>
  <APIFormError {error} />
</section>
