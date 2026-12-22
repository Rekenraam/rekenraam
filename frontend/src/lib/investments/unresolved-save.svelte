<script lang="ts">
  import { m } from '#lib/paraglide/messages.js';

  // The unchanged entry's last save got no answer and may be recorded (#84).
  // The form offers to send that save again instead of a new preview, which
  // would be refused for what the save already moved.
</script>

<p role="status" class="rounded-(--radius-control) border border-border bg-surface px-3 py-2 text-sm text-foreground">
  {m.investments_save_unresolved()}
</p>
