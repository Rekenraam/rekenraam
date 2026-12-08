<script lang="ts">
  type Props = {
    /** The select's id; the text is `${id}-chosen`. */
    for: string;
    /** The chosen option's label, or nothing while no option is chosen. */
    label: string | undefined;
  };

  let { for: control, label }: Props = $props();
</script>

<!-- A closed native select cuts a long label off at its edge, on a phone
     often before the detail that tells two namesakes apart (bug class 97).
     The chosen label is repeated here in full, wrapped. The select already
     gives assistive technology its full value, so this copy is hidden from it. -->
{#if label}
  <p id="{control}-chosen" aria-hidden="true" class="mt-1 text-sm text-foreground wrap-anywhere">{label}</p>
{/if}
