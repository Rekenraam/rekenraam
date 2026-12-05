<script lang="ts">
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import { editorOpen } from '#lib/components/editor-hold.svelte.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { openSearch } from './search-launcher.ts';
  import type { SearchResult, SearchScope } from './search-model.ts';

  // The object switcher ([#19](https://github.com/Rekenraam/rekenraam/issues/19), design "Objects"): a detail page's name is a
  // button opening the shared search with the object's kind as its scope
  // chip. A pick in that scope runs `onSelect`, which reopens the current
  // page for the chosen object; removing the chip makes it ordinary search.
  // The name stays the heading's text and the button's name; its purpose is
  // the title, which is its accessible description, so the heading's name
  // stays the object's name.
  let { label, scope, description, onSelect }: {
    label: string;
    scope: Exclude<SearchScope, 'all'>;
    description: string;
    onSelect: (item: SearchResult) => void | Promise<void>;
  } = $props();
  // Search never opens over an editor open beside the page (#490).
  const held = $derived(editorOpen());
</script>

<button type="button" aria-haspopup="dialog" aria-disabled={held ? 'true' : undefined}
  title={held ? m.search_editor_open() : description} onclick={() => { if (!held) openSearch({ scope, onSelect }); }}
  class="-mx-1 inline-flex min-h-11 max-w-full items-center gap-1 rounded-(--radius-control) px-1 text-left hover:bg-control-hover aria-disabled:cursor-not-allowed aria-disabled:hover:bg-transparent print:mx-0 print:px-0">
  <span class="truncate">{label}</span>
  <ChevronDown size={20} aria-hidden="true" class="shrink-0 text-muted print:hidden" />
</button>
