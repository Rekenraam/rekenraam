<script lang="ts">
  import { m } from '#lib/paraglide/messages.js';

  // The unchanged entry's last save got no answer and may be recorded (#84).
  // The form offers to send that save again instead of a new preview, which
  // would be refused for what the save already moved. Once the server may have
  // forgotten the save's key, a repeat could record it twice: the owner checks
  // instead, and an entry kept beyond its form restarts from here.
  let { expired, onRestart }: { expired: boolean; onRestart?: () => void } = $props();
</script>

<div role="status" class="space-y-2 rounded-(--radius-control) border border-border bg-surface px-3 py-2 text-sm text-foreground">
  <p>{expired ? m.request_key_expired() : m.investments_save_unresolved()}</p>
  {#if expired && onRestart}
    <button type="button" onclick={onRestart}
      class="min-h-11 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-semibold text-foreground hover:bg-control-hover">
      {m.request_key_expired_restart()}
    </button>
  {/if}
</div>
