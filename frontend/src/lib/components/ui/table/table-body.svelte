<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<tbody class={cn("[&_tr:last-child]:border-0", className)}>
  <slot />
</tbody>
