<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<th class={cn("h-10 px-2 text-left align-middle font-medium text-muted-foreground [&:has([role=checkbox])]:pr-0 [&>[role=checkbox]]:translate-y-[2px]", className)}>
  <slot />
</th>
