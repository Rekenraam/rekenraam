<script lang="ts" generics="R extends Record<string, any>, M extends { key: string; beforeIndex: number }">
  import type { Snippet } from 'svelte';
  import type { Attachment } from 'svelte/attachments';
  import StatePanel from '#lib/components/state-panel.svelte';
  import { m } from '#lib/paraglide/messages.js';
  import { markersByRowIndex } from './register-statements.ts';
  import type { Column, ColumnPriority } from './transaction-table-types.ts';

  let {
    rows,
    columns,
    rowId,
    isLoading = false,
    isFetchingNextPage = false,
    hasNextPage = false,
    onLoadMore,
    error = null,
    onRetry,
    onRowClick,
    emptyTitle = m.transactions_empty_title(),
    emptyCopy = m.transactions_empty_copy(),
    markers = [],
    marker
  }: {
    rows: R[];
    columns: Column<R>[];
    /**
     * Stable identity for a row, from its server ID. Rows are keyed on it, so
     * a row that shifts position across refetches keeps its DOM and focus.
     */
    rowId: (row: R) => string;
    isLoading?: boolean;
    isFetchingNextPage?: boolean;
    hasNextPage?: boolean;
    onLoadMore: () => void;
    error?: Error | null;
    onRetry?: () => void;
    onRowClick?: (row: R) => void;
    /** Empty-state copy for a list with a narrower meaning than "transactions". */
    emptyTitle?: string;
    emptyCopy?: string;
    /**
     * Full-width rows that are not data rows, placed before the row at
     * `beforeIndex` (or after the last row when it equals the row count):
     * the register's statement rows (#595). They take no part in row
     * selection, keyboard row navigation or row clicks.
     */
    markers?: M[];
    marker?: Snippet<[M]>;
  } = $props();

  const markerGroups = $derived(markersByRowIndex(markers, rows.length));

  let container: HTMLDivElement | undefined = $state();
  // The row that focus last entered, by arrow key, Tab or click. By id, so a
  // refresh that moves the row moves its selected state too.
  let focusedRowID = $state<string>();

  // IntersectionObserver for infinite scroll — never fires while a fetch is in flight.
  const loadMoreWhenVisible: Attachment<HTMLElement> = (sentinel) => {
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0]?.isIntersecting && hasNextPage && !isFetchingNextPage) {
          onLoadMore();
        }
      },
      { rootMargin: '200px' }
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  };

  function handleRowKeydown(e: KeyboardEvent, index: number, row: R) {
    // Keys pressed on a control inside the row (row actions, reorder arrows)
    // belong to that control: Enter on a button must not also open the row.
    if (e.target !== e.currentTarget) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      focusRow(Math.min(index + 1, rows.length - 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      focusRow(Math.max(index - 1, 0));
    } else if (e.key === 'Enter' && onRowClick) {
      e.preventDefault();
      onRowClick(row);
    }
  }

  function focusRow(index: number) {
    const rowEls = container?.querySelectorAll<HTMLElement>('[data-table-row]');
    rowEls?.[index]?.focus();
  }

  const PRIORITY_CLASSES: Record<ColumnPriority, string> = {
    1: '',
    2: 'hidden min-[600px]:table-cell',
    3: 'hidden min-[900px]:table-cell'
  };

  function priorityClass(column: Column<R>) {
    return PRIORITY_CLASSES[column.priority ?? 1];
  }

  function alignClass(column: Column<R>) {
    return column.align === 'right' ? 'text-right' : 'text-left';
  }
</script>

{#snippet markerRows(index: number)}
  {#if marker}
    {#each markerGroups.get(index) ?? [] as item (item.key)}
      <tr class="border-b border-border/50 bg-background" data-table-marker>
        <td class="px-3 py-2" colspan={columns.length}>
          {@render marker(item)}
        </td>
      </tr>
    {/each}
  {/if}
{/snippet}

{#snippet headerRow(skeleton: boolean)}
  <thead>
    <tr class="sticky top-0 z-10 border-b border-border bg-surface">
      {#each columns as column (column.key)}
        <th
          class={`px-3 py-2.5 text-xs font-semibold uppercase tracking-widest text-muted ${skeleton ? 'text-left' : alignClass(column)} ${priorityClass(column)}`}
          style={column.width ? `width: ${column.width}` : undefined}
        >
          {column.header}
        </th>
      {/each}
    </tr>
  </thead>
{/snippet}

<div class="flex flex-col overflow-hidden" bind:this={container} data-transaction-table>
  {#if isLoading && rows.length === 0}
    <!-- Initial loading skeleton -->
    <div class="overflow-x-auto">
      <table class="w-full border-collapse text-sm">
        {@render headerRow(true)}
        <tbody>
          {#each { length: 6 } as _, i (i)}
            <tr class="border-b border-border/50">
              {#each columns as column (column.key)}
                <td class={`px-3 py-3 ${priorityClass(column)}`}>
                  <div class="h-4 animate-pulse rounded bg-surface-strong"></div>
                </td>
              {/each}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else if error}
    <div class="p-4">
      <StatePanel alert title={m.transactions_error_title()} copy={m.transactions_error_copy()}>
        {#if onRetry}
          <button
            type="button"
            onclick={onRetry}
            class="rounded-(--radius-control) bg-accent px-4 py-2 text-sm font-semibold text-accent-foreground hover:opacity-95"
          >
            {m.transactions_retry()}
          </button>
        {/if}
      </StatePanel>
    </div>
  {:else if rows.length === 0 && markers.length === 0}
    <div class="p-4">
      <StatePanel title={emptyTitle} copy={emptyCopy} />
    </div>
  {:else}
    <div class="overflow-x-auto">
      <table class="w-full border-collapse text-sm">
        {@render headerRow(false)}
        <tbody>
          {#each rows as row, i (rowId(row))}
            {const isClickable = $derived(!!onRowClick)}
            {@render markerRows(i)}
            <!--
              No role="button" here (R3a). A <tr> is already a row, and rows may
              carry aria-selected while buttons may not — that was one violation.
              The other was nesting: these rows contain their own buttons and
              links, and a button may not contain interactive descendants. Left
              as a row, the markup is valid and the behaviour is unchanged: the
              row stays focusable and its keydown handler still opens it.
            -->
            <tr
              data-table-row
              tabindex={isClickable ? 0 : undefined}
              aria-selected={focusedRowID === rowId(row)}
              class={`border-b border-border/50 outline-none transition-colors ${isClickable ? 'cursor-pointer hover:bg-row-hover focus:bg-row-hover' : ''}`}
              onclick={() => onRowClick?.(row)}
              onfocusin={() => { focusedRowID = rowId(row); }}
              onkeydown={(e) => handleRowKeydown(e, i, row)}
            >
              {#each columns as column (column.key)}
                <td class={`px-3 py-3 ${alignClass(column)} ${priorityClass(column)}`}>
                  {@render column.cell(row)}
                </td>
              {/each}
            </tr>
          {/each}
          {@render markerRows(rows.length)}
        </tbody>
      </table>
    </div>

    <!-- Infinite scroll sentinel + fallback button -->
    <div {@attach loadMoreWhenVisible} class="h-px w-full"></div>

    {#if hasNextPage}
      <div class="flex justify-center py-4">
        <button
          type="button"
          onclick={() => { if (!isFetchingNextPage) onLoadMore(); }}
          disabled={isFetchingNextPage}
          class="rounded-(--radius-control) border border-border px-4 py-2 text-sm font-medium text-foreground hover:bg-surface-strong disabled:opacity-50"
        >
          {#if isFetchingNextPage}
            <span class="flex items-center gap-2">
              <span class="h-4 w-4 animate-spin rounded-full border-2 border-border border-t-accent"></span>
              {m.transactions_loading_title()}
            </span>
          {:else}
            {m.transactions_load_more()}
          {/if}
        </button>
      </div>
    {/if}
  {/if}
</div>
