<script lang="ts">
  import type { Snippet } from 'svelte';

  type Tone = 'neutral' | 'accent' | 'danger' | 'positive' | 'warning';

  let {
    tone = 'neutral',
    children
  }: {
    tone?: Tone;
    children?: Snippet;
  } = $props();
</script>

<span
  class={[
    'inline-flex min-h-6 items-center rounded-[var(--radius-control)] px-2.5 py-1 text-xs font-semibold',
    {
      'bg-surface-strong text-muted': tone === 'neutral',
      'status-accent-soft text-accent': tone === 'accent',
      'bg-danger-soft text-danger': tone === 'danger',
      'bg-positive-soft text-positive': tone === 'positive',
      'bg-warning-soft text-warning': tone === 'warning'
    }
  ]}
>
  {#if children}
    {@render children()}
  {/if}
</span>
