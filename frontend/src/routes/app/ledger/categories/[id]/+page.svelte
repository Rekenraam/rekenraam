<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { m } from '#lib/paraglide/messages.js';
  import { breadcrumbs, routeFor } from '#lib/navigation/routes.ts';
  import { switchedCategoryHref } from '#lib/navigation/switched-page.ts';
  import { categoriesQueryOptions } from '#lib/api/categories.ts';
  import CategoryTransactions from '#lib/transactions/category-transactions.svelte';
  import TransactionWorkspace, { type TransactionWorkspaceCreate } from '#lib/transactions/transaction-workspace.svelte';
  import { categoryAncestors, categoryDisplayName } from '#lib/categories/category-labels.ts';
  import ObjectSwitcher from '#lib/search/object-switcher.svelte';
  import type { SearchResult } from '#lib/search/search-model.ts';

  const categoryID = $derived(Number(page.params.id));

  const categoriesQuery = createQuery(() => categoriesQueryOptions({ includeArchived: true }));
  const category = $derived(categoriesQuery.data?.categories.find((c) => c.id === categoryID));
  const categoryName = $derived(category ? categoryDisplayName(category) : m.categories_title());

  // The hierarchy (*Categories › Housing › Energy*) follows the Categories
  // tab, each ancestor linking to its own page ([#19](https://github.com/Rekenraam/rekenraam/issues/19)).
  const pageBreadcrumbs = $derived.by(() => {
    const base = breadcrumbs(routeFor(page.url.pathname));
    if (!category) return base;
    const byID = new Map((categoriesQuery.data?.categories ?? []).map((c) => [c.id, c]));
    return [...base, ...categoryAncestors(category, byID).map((ancestor) => ({
      label: categoryDisplayName(ancestor), href: `/app/ledger/categories/${ancestor.id}`
    }))];
  });

  // The name switches to another category, keeping the list's filters
  // ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). The list writes them shallowly (#326).
  async function switchCategory(item: SearchResult) {
    if (item.objectId === undefined) return;
    await goto(switchedCategoryHref(page.shallow?.url ?? page.url, item.objectId));
  }

  // A new transaction starts in this category (#185) when it can take
  // postings, on Deposit for income and Withdrawal otherwise (#506); a
  // summary or archived category still allows unassigned entry.
  const create = $derived<TransactionWorkspaceCreate>({
    kind: 'entry',
    defaults: category?.status === 'active' && category.allows_postings
      ? { categoryID: category.id, tab: category.category_type === 'income' ? 'in' : 'out' }
      : undefined
  });
</script>

{#snippet switcher()}
  <ObjectSwitcher label={categoryName} scope="category" description={m.search_switch_category()} onSelect={switchCategory} />
{/snippet}

<!-- Keyed: the switcher and history move between categories on this same
     page, and a transaction opened beside one category's list, with its
     correction and reversal actions or a pending load, is not the next's
     ([#19](https://github.com/Rekenraam/rekenraam/issues/19), PR 131 review). -->
{#key categoryID}
<TransactionWorkspace title={categoryName} heading={category ? switcher : undefined} breadcrumbs={pageBreadcrumbs} {create}>
  {#snippet list(actions, csrfToken)}
    <CategoryTransactions {categoryID} {csrfToken} {actions} onRowClick={actions.showDetail} />
  {/snippet}
</TransactionWorkspace>
{/key}
