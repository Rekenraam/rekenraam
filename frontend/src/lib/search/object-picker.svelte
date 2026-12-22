<script lang="ts">
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import { editorOpen } from '#lib/components/editor-hold.svelte.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { openSearch } from './search-launcher.ts';
  import type { SearchResult, SearchScope } from './search-model.ts';

  // A form's object field as the object switcher ([#19](https://github.com/Rekenraam/rekenraam/issues/19), design "Objects"): a
  // button showing the chosen object that opens the shared search scoped to
  // its kind and narrowed by `filter` to the objects the form takes, grouped
  // as the switcher groups them. Reconcile picks its account this way. The
  // field's label and the chosen object name the button together (*Account
  // Checking*); choosing runs `onSelect`, and the search's dialog returns
  // focus here.
  let { id, labelID, value, placeholder, scope, filter, disabled = false, onSelect }: {
    id: string;
    labelID: string;
    value: string | undefined;
    placeholder: string;
    scope: Exclude<SearchScope, 'all'>;
    filter: (item: SearchResult) => boolean;
    disabled?: boolean;
    onSelect: (item: SearchResult) => void | Promise<void>;
  } = $props();
  // Search never opens over an editor open beside the page (#490).
  const held = $derived(editorOpen());
</script>

<button {id} type="button" aria-haspopup="dialog" aria-labelledby="{labelID} {id}-value" {disabled}
  aria-disabled={held ? 'true' : undefined} title={held ? m.search_editor_open() : undefined}
  onclick={() => { if (!held) openSearch({ scope, filter, onSelect }); }}
  class="mt-1.5 flex min-h-11 w-full items-center gap-2 rounded-(--radius-control) border border-border bg-control px-3 text-left text-sm text-foreground shadow-sm transition-colors hover:bg-control-hover focus:border-accent disabled:cursor-not-allowed disabled:opacity-70 aria-disabled:cursor-not-allowed">
  <span id="{id}-value" class="min-w-0 flex-1 py-2 wrap-anywhere {value === undefined ? 'text-muted' : ''}">{value ?? placeholder}</span>
  <ChevronDown size={16} aria-hidden="true" class="shrink-0 text-muted" />
</button>
