import type { Snippet } from 'svelte';

/**
 * Priority controls responsive column hiding:
 * 1 = always shown
 * 2 = hidden below ~600px
 * 3 = hidden below ~900px
 *
 * Hiding is CSS-driven (see PRIORITY_CLASSES in transaction-table.svelte), so
 * prerendered markup matches first paint.
 */
export type ColumnPriority = 1 | 2 | 3;

export type ColumnAlign = 'left' | 'right';

export type Column<R> = {
  key: string;
  header: string;
  width?: string;
  align?: ColumnAlign;
  priority?: ColumnPriority;
  cell: Snippet<[R]>;
};
