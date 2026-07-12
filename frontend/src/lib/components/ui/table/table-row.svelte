<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  import type { HTMLAttributes } from "svelte/elements";

  let {
    class: className,
    ...restProps
  }: HTMLAttributes<HTMLTableRowElement> & { class?: ClassValue } = $props();
</script>

<tr
  class={cn("border-b transition-colors hover:bg-muted/50 data-[state=selected]:bg-muted", className)}
  {...restProps}
>
  <slot />
</tr>
