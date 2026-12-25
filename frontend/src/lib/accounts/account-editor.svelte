<script lang="ts">
  import { accountOptionLabel, institutionOptionLabel } from '#lib/accounts/account-labels.ts';
  import { tick, untrack } from 'svelte';
  import Plus from '@lucide/svelte/icons/plus';
  import Save from '@lucide/svelte/icons/save';
  import X from '@lucide/svelte/icons/x';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import ModalDialog from '#lib/components/modal-dialog.svelte';
  import {
    createAccountAdvanced,
    getAccount,
    updateAccount,
    type AccountResponse
  } from '#lib/api/accounts.ts';
  import { APIClientError } from '#lib/api/client.ts';
  import { getCurrencies, type CurrencyResponse } from '#lib/api/currencies.ts';
  import { saveOutcomeUnknown } from '#lib/api/request-key.ts';
  import type { InstitutionResponse } from '#lib/api/institutions.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { deriveRecordCode } from '#lib/record-code.ts';
  import type { LocalizedCurrencyCatalogEntry } from '#lib/install-gate/currency-options.ts';
  import {
    accountDisplayName,
    accountKindClass,
    accountKindGroups,
    accountKindLabel,
    type ManagedAccountClass,
    type AccountKind
  } from './account-labels';
  import { holdsAccountEdit, isAccountVersionStale, saveAccountEdit, type AccountEdit } from './account-version.ts';

  type AccountEditorMode = 'create' | 'edit';

  let {
    mode,
    account,
    accounts,
    institutions,
    currencies,
    currencyCatalog,
    defaultCurrencyCommodityID,
    csrfToken,
    refreshLists,
    onSaved,
    onSaveFailed,
    onCancel,
    onQuickInstitution
  }: {
    mode: AccountEditorMode;
    account?: AccountResponse;
    accounts: AccountResponse[];
    institutions: InstitutionResponse[];
    currencies: CurrencyResponse[];
    currencyCatalog: LocalizedCurrencyCatalogEntry[];
    defaultCurrencyCommodityID?: number;
    csrfToken?: string;
    /** Rereads the accounts, institutions and currencies above; rejects when it cannot. */
    refreshLists?: () => Promise<void>;
    onSaved: () => Promise<void> | void;
    /** Told of every failed save, so one can be reported after this form is gone. */
    onSaveFailed: (name: string, error: unknown) => Promise<void> | void;
    onCancel: () => void;
    onQuickInstitution: () => void;
  } = $props();

  const inputClass =
    'mt-1.5 h-10 w-full rounded-[var(--radius-control)] border border-border bg-control px-3 text-sm text-foreground shadow-sm outline-none transition placeholder:text-muted hover:bg-control-hover focus:border-accent disabled:cursor-not-allowed disabled:opacity-70';
  const textAreaClass =
    'mt-1.5 min-h-20 w-full rounded-[var(--radius-control)] border border-border bg-control px-3 py-2 text-sm text-foreground shadow-sm outline-none transition placeholder:text-muted hover:bg-control-hover focus:border-accent';
  const labelClass = 'block text-xs font-semibold uppercase tracking-[0.12em] text-muted';
  const otherCurrencyOptionValue = '__other_currency__';

  // The account as this form read it: its fields and the version a save names
  // always come from this one read, never from a later refresh of the lists.
  // Loading the current account replaces it.
  let base = $derived(account);
  let accountID = $state<number | undefined>(undefined);
  let name = $state('');
  let code = $state('');
  let accountKind = $state<AccountKind>('checking');
  const accountClass = $derived(accountKindClass(accountKind));
  let parentAccountID = $state('');
  let institutionID = $state('');
  let countryCode = $state('');
  let defaultCommodityID = $state('');
  let defaultCommodityCode = $state('');
  let allowsPostings = $state(true);
  let numberLast4 = $state('');
  let openedOn = $state('');
  let effectiveFrom = $state('');
  let changeReason = $state('');
  let commentMarkdown = $state('');
  let pending = $state(false);
  let formError = $state<unknown>(undefined);
  // Why the last save of an edit was refused: the account changed, or was
  // deleted, after this form read it.
  let staleEdit = $state<'changed' | 'deleted' | null>(null);
  let loadingCurrent = $state(false);
  let nameField = $state<HTMLInputElement>();
  let cancelButton = $state<HTMLButtonElement>();
  // Saves of this edit that got no definite answer. The server may have
  // applied one, which makes the version this form holds an old one.
  let unanswered: AccountEdit[] = [];
  let codeEdited = $state(false);
  let currencyDialogOpen = $state(false);
  let currencySearch = $state('');

  const parentOptions = $derived.by(() => {
    return accounts.filter(
      (candidate: AccountResponse) =>
        candidate.status !== 'archived' &&
        candidate.account_class === accountClass &&
        candidate.id !== accountID &&
        !candidate.is_system
    );
  });
  const selectedParent = $derived.by(() => {
    return parentOptions.find((parent: AccountResponse) => String(parent.id) === parentAccountID);
  });
  const selectedParentInstitution = $derived.by(() => {
    if (!selectedParent?.institution_id) {
      return undefined;
    }

    return institutions.find((institution: InstitutionResponse) => institution.id === selectedParent.institution_id);
  });
  const activeInstitutions = $derived.by(() => {
    return institutions.filter(
      (institution: InstitutionResponse) =>
        institution.status === 'active' ||
        institution.id === base?.institution_id ||
        institution.id === selectedParent?.institution_id
    );
  });
  const accountTypeGroups = $derived(accountKindGroups());
  const selectableAccountKinds = $derived(accountTypeGroups.flatMap((group) => group.kinds));
  const currencyRequired = $derived(accountKindRequiresDefaultCurrency(accountClass, accountKind));
  const currencyOptions = $derived.by<CurrencyResponse[]>(() => {
    const currencyByID = new Map<number, CurrencyResponse>();
    for (const currency of currencies) {
      currencyByID.set(currency.id, currency);
    }
    const ids: number[] = [];

    addCurrencyID(ids, currencyByID, defaultCurrencyCommodityID);
    for (const candidate of accounts) {
      if (candidate.status === 'active') {
        addCurrencyID(ids, currencyByID, candidate.default_commodity_id);
      }
    }
    addCurrencyID(ids, currencyByID, base?.default_commodity_id);
    addCurrencyID(ids, currencyByID, defaultCommodityID === '' ? undefined : Number(defaultCommodityID));

    return ids
      .map((id) => currencyByID.get(id))
      .filter((currency: CurrencyResponse | undefined): currency is CurrencyResponse => currency !== undefined);
  });
  const selectedCatalogCurrency = $derived.by(() => {
    if (defaultCommodityCode === '') {
      return undefined;
    }

    return currencyCatalog.find((currency: LocalizedCurrencyCatalogEntry) => currency.code === defaultCommodityCode);
  });
  const currencyPlaceholder = $derived(
    selectedCatalogCurrency
      ? m.accounts_field_pending_currency({ code: selectedCatalogCurrency.code, name: selectedCatalogCurrency.name })
      : currencyRequired
        ? m.accounts_field_choose_currency()
        : m.accounts_field_no_currency()
  );
  const structureLocked = $derived(mode === 'edit' && !!base?.has_activity);
  const filteredCurrencyCatalog = $derived.by(() => {
    const query = currencySearch.trim().toLocaleLowerCase();
    const values = query
      ? currencyCatalog.filter((currency: LocalizedCurrencyCatalogEntry) =>
          [currency.code, currency.name, currency.english_name].join(' ').toLocaleLowerCase().includes(query)
        )
      : currencyCatalog;

    return values.slice(0, 30);
  });
  const institutionLockedByParent = $derived(!!selectedParent);
  const institutionLocked = $derived(institutionLockedByParent || structureLocked);
  const institutionInheritanceHint = $derived.by(() => {
    if (!selectedParent) {
      return '';
    }

    if (!selectedParent.institution_id) {
      return m.accounts_inherited_no_institution_hint({ parent: accountDisplayName(selectedParent) });
    }

    return m.accounts_inherited_institution_hint({
      parent: accountDisplayName(selectedParent),
      institution: selectedParentInstitution?.name ?? m.accounts_group_unknown_institution()
    });
  });
  const title = $derived(mode === 'edit' ? m.accounts_form_edit_title() : m.accounts_form_create_title());
  const submitLabel = $derived(
    pending
      ? mode === 'edit'
        ? m.accounts_form_save_pending()
        : m.accounts_form_create_pending()
      : mode === 'edit'
        ? m.accounts_form_save()
        : m.accounts_form_create()
  );

  // Reset the form only when the edited account or mode changes. Reference
  // data (currencies, the book default) can refetch while the form is open;
  // reading it tracked here would wipe the owner's unsaved input.
  $effect(() => {
    const nextAccount = base;
    const nextMode = mode;
    untrack(() => resetForm(nextAccount, nextMode));
  });

  function resetForm(source: AccountResponse | undefined, formMode: AccountEditorMode) {
    accountID = source?.id;
    name = source?.name ?? '';
    code = source?.code ?? deriveRecordCode(source?.name ?? '');
    codeEdited = formMode === 'edit' && !!source?.code;
    const nextAccountKind = managedAccountKind(source?.account_kind);
    const nextAccountClass = accountKindClass(nextAccountKind);
    accountKind = nextAccountKind;
    parentAccountID = source?.parent_account_id ? String(source.parent_account_id) : '';
    institutionID = source?.institution_id ? String(source.institution_id) : '';
    countryCode = source?.country_code ?? '';
    defaultCommodityID = source?.default_commodity_id
      ? String(source.default_commodity_id)
      : defaultCurrencyID(nextAccountClass, nextAccountKind, currencies, defaultCurrencyCommodityID);
    defaultCommodityCode = '';
    allowsPostings = source?.allows_postings ?? true;
    numberLast4 = source?.number_last4 ?? '';
    openedOn = source?.opened_on ?? '';
    effectiveFrom = formMode === 'edit' ? '' : (source?.effective_from ?? '');
    changeReason = '';
    commentMarkdown = source?.comment_markdown ?? '';
    formError = undefined;
    staleEdit = null;
    unanswered = [];
  }

  $effect(() => {
    if (!selectableAccountKinds.includes(accountKind)) {
      accountKind = defaultAccountKind();
    }
  });

  $effect(() => {
    if (mode !== 'create') {
      return;
    }

    if (currencyRequired) {
      if (defaultCommodityID === '' && defaultCommodityCode === '') {
        defaultCommodityID = defaultCurrencyID(accountClass, accountKind, currencies, defaultCurrencyCommodityID);
      }
    } else {
      defaultCommodityID = '';
      defaultCommodityCode = '';
    }
  });

  $effect(() => {
    // The account's own parent can be missing from the list, which leaves out
    // archived accounts. That does not make it unsuitable: dropping it here
    // would take the account out from under it on the next save.
    if (parentAccountID === String(base?.parent_account_id) && !accounts.some((candidate) => String(candidate.id) === parentAccountID)) {
      return;
    }
    if (parentAccountID !== '' && !parentOptions.some((parent: AccountResponse) => String(parent.id) === parentAccountID)) {
      parentAccountID = '';
    }
  });

  $effect(() => {
    if (selectedParent) {
      institutionID = selectedParent.institution_id ? String(selectedParent.institution_id) : '';
    }
  });

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();

    if (!csrfToken) {
      formError = new Error(m.accounts_form_missing_session());
      return;
    }

    pending = true;
    formError = undefined;
    staleEdit = null;
    const edit = requestFromForm();
    const savedName = mode === 'edit' && base ? accountDisplayName(base) : edit.name;

    try {
      if (mode === 'edit' && base) {
        await saveEdit(base, edit, csrfToken);
      } else {
        await createAccountAdvanced(edit, csrfToken);
      }

      await onSaved();
    } catch (error) {
      if (mode === 'edit' && isAccountVersionStale(error)) {
        staleEdit = 'changed';
      } else if (mode === 'edit' && isNotFound(error)) {
        staleEdit = 'deleted';
      } else {
        formError = error;
        if (mode === 'edit' && saveOutcomeUnknown(error)) unanswered.push(edit);
      }
      void onSaveFailed(savedName, error);
    } finally {
      pending = false;
    }
  }

  async function saveEdit(from: AccountResponse, edit: AccountEdit, token: string) {
    // The account names its currency by ID. A save that added the currency
    // cannot be recognised from the currencies this form was opened with.
    let known = currencies;
    await saveAccountEdit(from, edit, unanswered, {
      send: (request) => updateAccount(from.id, request, token),
      read: async () => {
        if (edit.default_commodity_code) known = (await getCurrencies()).currencies;
        return getAccount(from.id);
      },
      holds: (stored, sent) =>
        holdsAccountEdit(stored, sent, {
          currencyCode: (id) => known.find((currency) => currency.id === id)?.code,
          inheritedCountry: ({ parent_account_id: parentID, institution_id: institution }) =>
            parentID
              ? accounts.find((candidate) => candidate.id === parentID)?.country_code
              : institutions.find((candidate) => candidate.id === institution)?.country_code
        })
    });
  }

  function isNotFound(error: unknown): boolean {
    return error instanceof APIClientError && error.code === 'NOT_FOUND';
  }

  /** Restarts the edit from the stored account, replacing what the form holds. */
  async function loadCurrentAccount() {
    if (!base || loadingCurrent || pending) return;
    loadingCurrent = true;
    formError = undefined;
    try {
      const current = await getAccount(base.id);
      // Its parent, institution or currency can be newer than the lists.
      await refreshLists?.();
      base = current;
    } catch (error) {
      if (!isNotFound(error)) {
        formError = error;
        return;
      }
      staleEdit = 'deleted';
      // Take it off the list too. The notice stands when that fails.
      void refreshLists?.().catch(() => {});
    } finally {
      loadingCurrent = false;
    }
    // The button that had focus is gone; Cancel is what is left to do for a
    // deleted account.
    await tick();
    (staleEdit === 'deleted' ? cancelButton : nameField)?.focus();
  }

  function requestFromForm(): AccountEdit {
    const request: AccountEdit = {
      name: name.trim(),
      account_class: accountClass,
      account_kind: accountKind,
      allows_postings: allowsPostings
    };

    assignString(request, 'code', code);
    assignNumber(request, 'parent_account_id', parentAccountID);
    assignNumber(request, 'institution_id', institutionID);
    assignString(request, 'country_code', countryCode.toUpperCase());
    assignNumber(request, 'default_commodity_id', defaultCommodityID);
    assignString(request, 'default_commodity_code', defaultCommodityCode);
    assignString(request, 'number_last4', numberLast4);
    assignString(request, 'opened_on', openedOn);
    assignString(request, 'effective_from', effectiveFrom);
    assignString(request, 'change_reason', changeReason);
    assignString(request, 'comment_markdown', commentMarkdown);

    return request;
  }

  function handleNameInput(event: Event) {
    name = event.currentTarget instanceof HTMLInputElement ? event.currentTarget.value : '';
    if (!codeEdited) {
      code = deriveRecordCode(name);
    }
  }

  function handleCodeInput(event: Event) {
    code = event.currentTarget instanceof HTMLInputElement ? event.currentTarget.value : '';
    codeEdited = true;
  }

  function handleCurrencySelect(event: Event) {
    if (!(event.currentTarget instanceof HTMLSelectElement)) {
      return;
    }

    if (event.currentTarget.value === otherCurrencyOptionValue) {
      event.currentTarget.value = defaultCommodityID;
      currencyDialogOpen = true;
      return;
    }

    defaultCommodityID = event.currentTarget.value;
    defaultCommodityCode = '';
  }

  function chooseCatalogCurrency(currency: LocalizedCurrencyCatalogEntry) {
    defaultCommodityID = '';
    defaultCommodityCode = currency.code;
    currencyDialogOpen = false;
    currencySearch = '';
  }

  function assignString<T extends Record<string, unknown>>(target: T, key: keyof T, value: string) {
    const trimmed = value.trim();
    if (trimmed !== '') {
      target[key] = trimmed as T[keyof T];
    }
  }

  function assignNumber<T extends Record<string, unknown>>(target: T, key: keyof T, value: string) {
    if (value !== '') {
      target[key] = Number(value) as T[keyof T];
    }
  }

  function addCurrencyID(ids: number[], currencyByID: ReadonlyMap<number, CurrencyResponse>, value?: number) {
    if (!value || !currencyByID.has(value) || ids.includes(value)) {
      return;
    }

    ids.push(value);
  }

  function defaultCurrencyID(
    accountClassValue: ManagedAccountClass,
    accountKindValue: AccountKind,
    values: CurrencyResponse[],
    preferredID?: number
  ): string {
    if (!accountKindRequiresDefaultCurrency(accountClassValue, accountKindValue)) {
      return '';
    }

    if (preferredID && values.some((currency: CurrencyResponse) => currency.id === preferredID)) {
      return String(preferredID);
    }

    return values[0]?.id ? String(values[0].id) : '';
  }

  function defaultAccountKind(): AccountKind {
    return 'checking';
  }

  function managedAccountKind(value?: AccountKind): AccountKind {
    if (value && accountKindGroups().some((group) => group.kinds.includes(value))) {
      return value;
    }

    return defaultAccountKind();
  }

  function accountKindRequiresDefaultCurrency(accountClassValue: ManagedAccountClass, accountKindValue: AccountKind): boolean {
    if (accountClassValue !== 'asset' && accountClassValue !== 'liability') {
      return false;
    }

    return accountKindValue !== 'receivable' && accountKindValue !== 'payable';
  }

</script>

<form class="space-y-4" onsubmit={handleSubmit}>
  <div class="flex items-start justify-between gap-3">
    <div class="min-w-0">
      <h2 class="text-base font-semibold text-foreground">{title}</h2>
      {#if mode === 'edit' && base}
        <p class="mt-1 truncate text-sm text-muted">{accountDisplayName(base)}</p>
      {/if}
    </div>
    <button
      type="button"
      class="inline-flex h-9 w-9 items-center justify-center rounded-(--radius-control) border border-border bg-control text-foreground transition hover:bg-control-hover"
      onclick={onCancel}
      aria-label={m.accounts_form_cancel()}
      title={m.accounts_form_cancel()}
    >
      <X size={16} aria-hidden="true" />
    </button>
  </div>

  <div class="grid gap-3 sm:grid-cols-2">
    <label>
      <span class={labelClass}>{m.accounts_field_name()}</span>
      <input bind:this={nameField} value={name} class={inputClass} required maxlength="200" oninput={handleNameInput} />
    </label>

    <label>
      <span class={labelClass}>{m.accounts_field_kind()}</span>
      <select bind:value={accountKind} class={inputClass} disabled={structureLocked}>
        {#each accountTypeGroups as group (group.label)}
          <optgroup label={group.label}>
            {#each group.kinds as kind (kind)}
              <option value={kind}>{accountKindLabel(kind)}</option>
            {/each}
          </optgroup>
        {/each}
      </select>
      {#if structureLocked}
        <p class="mt-1.5 text-xs leading-5 text-muted">{m.accounts_structure_locked_hint()}</p>
      {/if}
    </label>

    <label>
      <span class={labelClass}>{m.accounts_field_parent()}</span>
      <select bind:value={parentAccountID} class={inputClass} disabled={structureLocked}>
        <option value="">{m.accounts_field_no_parent()}</option>
        {#each parentOptions as parent (parent.id)}
          <option value={String(parent.id)}>{accountOptionLabel(parent, parentOptions, undefined, institutions)}</option>
        {/each}
      </select>
    </label>

    <label>
      <span class={labelClass}>{m.accounts_field_institution()}</span>
      <select bind:value={institutionID} class={inputClass} disabled={institutionLocked}>
        <option value="">{m.accounts_field_no_institution()}</option>
        {#each activeInstitutions as institution (institution.id)}
          <option value={String(institution.id)}>{institutionOptionLabel(institution, activeInstitutions)}</option>
        {/each}
      </select>
      {#if institutionInheritanceHint}
        <p class="mt-1.5 text-xs leading-5 text-muted">{institutionInheritanceHint}</p>
      {/if}
    </label>

    <label>
      <span class={labelClass}>{m.accounts_field_currency()}</span>
      <select value={defaultCommodityID} class={inputClass} onchange={handleCurrencySelect} disabled={structureLocked}>
        {#if selectedCatalogCurrency}
          <option value="">{currencyPlaceholder}</option>
        {:else if currencyRequired}
          <option value="" disabled>{currencyPlaceholder}</option>
        {:else}
          <option value="">{currencyPlaceholder}</option>
        {/if}
        {#each currencyOptions as currency (currency.id)}
          <option value={String(currency.id)}>{currency.code} {currency.display_symbol}</option>
        {/each}
        <option value={otherCurrencyOptionValue}>{m.accounts_field_other_currency()}</option>
      </select>
    </label>

  </div>

  <label class="flex items-center gap-3 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground">
    <input bind:checked={allowsPostings} type="checkbox" class="h-4 w-4 accent-accent" disabled={structureLocked} />
    {m.accounts_field_allows_postings()}
  </label>

  <details class="rounded-(--radius-control) border border-border bg-surface">
    <summary class="cursor-pointer px-3 py-2 text-sm font-semibold text-foreground">{m.form_advanced()}</summary>
    <div class="grid gap-3 border-t border-border px-3 py-3 sm:grid-cols-2">
      <label>
        <span class={labelClass}>{m.accounts_field_code()}</span>
        <input value={code} class={inputClass} maxlength="100" oninput={handleCodeInput} />
      </label>

      <label>
        <span class={labelClass}>{m.accounts_field_country()}</span>
        <input bind:value={countryCode} class={inputClass} maxlength="2" autocapitalize="characters" />
      </label>

      <label>
        <span class={labelClass}>{m.accounts_field_number_last4()}</span>
        <input bind:value={numberLast4} class={inputClass} maxlength="8" inputmode="numeric" />
      </label>

      <label>
        <span class={labelClass}>{m.accounts_field_opened_on()}</span>
        <input bind:value={openedOn} class={inputClass} type="date" disabled={structureLocked} />
      </label>

      <label>
        <span class={labelClass}>{m.accounts_field_effective_from()}</span>
        <input bind:value={effectiveFrom} class={inputClass} type="date" />
      </label>

      <label>
        <span class={labelClass}>{m.accounts_field_reason()}</span>
        <input bind:value={changeReason} class={inputClass} maxlength="500" />
      </label>

      <label class="sm:col-span-2">
        <span class={labelClass}>{m.accounts_field_comment()}</span>
        <textarea bind:value={commentMarkdown} class={textAreaClass} maxlength="5000"></textarea>
      </label>
    </div>
  </details>

  {#if activeInstitutions.length === 0 && !selectedParent}
    <button
      type="button"
      class="inline-flex items-center gap-2 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-semibold text-foreground transition hover:bg-control-hover"
      onclick={onQuickInstitution}
    >
      <Plus size={16} aria-hidden="true" />
      {m.accounts_quick_create_institution()}
    </button>
  {/if}

  <!-- Beside Save, where the owner is when a save is refused: on a phone the
       top of this form is off screen. -->
  {#if staleEdit}
    <div role="alert" class="space-y-2 rounded-(--radius-control) border border-warning/30 bg-warning-soft p-3 text-sm text-foreground">
      <p>{staleEdit === 'changed' ? m.accounts_form_changed() : m.accounts_form_deleted_elsewhere()}</p>
      {#if staleEdit === 'changed'}
        <button type="button" class="min-h-11 text-left font-semibold underline" aria-busy={loadingCurrent} onclick={loadCurrentAccount}>
          {loadingCurrent ? m.accounts_form_loading_current() : m.accounts_form_load_current()}
        </button>
      {/if}
    </div>
  {/if}
  <APIFormError error={formError} id="account-form-error" />

  <div class="flex flex-wrap items-center justify-end gap-2">
    <button
      type="button"
      class="inline-flex items-center gap-2 rounded-(--radius-control) border border-border bg-control px-4 py-2.5 text-sm font-semibold text-foreground transition hover:bg-control-hover"
      bind:this={cancelButton}
      onclick={onCancel}
    >
      <X size={16} aria-hidden="true" />
      {m.accounts_form_cancel()}
    </button>
    <button
      type="submit"
      class="inline-flex items-center gap-2 rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground transition hover:opacity-95 disabled:cursor-not-allowed disabled:opacity-60"
      disabled={pending || loadingCurrent}
    >
      <Save size={16} aria-hidden="true" />
      {submitLabel}
    </button>
  </div>

  {#if currencyDialogOpen}
    <ModalDialog labelledby="account-currency-title" onCancel={() => (currencyDialogOpen = false)} class="max-w-lg">
      <div class="flex items-start justify-between gap-3 border-b border-border px-4 py-3">
        <div class="min-w-0">
          <h3 id="account-currency-title" class="text-sm font-semibold text-foreground">{m.accounts_currency_dialog_title()}</h3>
          <p class="mt-1 text-xs leading-5 text-muted">{m.accounts_currency_dialog_copy()}</p>
        </div>
        <button
          type="button"
          class="inline-flex h-8 w-8 items-center justify-center rounded-(--radius-control) border border-border bg-control text-foreground transition hover:bg-control-hover"
          onclick={() => (currencyDialogOpen = false)}
          aria-label={m.accounts_currency_dialog_close()}
          title={m.accounts_currency_dialog_close()}
        >
          <X size={15} aria-hidden="true" />
        </button>
      </div>

      <div class="space-y-3 px-4 py-4">
        <label>
          <span class={labelClass}>{m.accounts_currency_dialog_search()}</span>
          <input
            bind:value={currencySearch}
            data-initial-focus
            class={inputClass}
            autocomplete="off"
            placeholder={m.accounts_currency_dialog_search_placeholder()}
          />
        </label>

        <div class="max-h-72 overflow-auto rounded-(--radius-control) border border-border">
          {#each filteredCurrencyCatalog as currency (currency.code)}
            <button
              type="button"
              class="flex w-full items-center justify-between gap-3 border-b border-border px-3 py-2 text-left text-sm transition last:border-b-0 hover:bg-row-hover"
              onclick={() => chooseCatalogCurrency(currency)}
            >
              <span class="min-w-0">
                <span class="block font-semibold text-foreground">{currency.code}</span>
                <span class="block truncate text-xs text-muted">{currency.name}</span>
              </span>
              <span class="shrink-0 text-muted">{currency.symbol}</span>
            </button>
          {:else}
            <p class="px-3 py-6 text-center text-sm text-muted">{m.accounts_currency_dialog_empty()}</p>
          {/each}
        </div>
      </div>
    </ModalDialog>
  {/if}
</form>
