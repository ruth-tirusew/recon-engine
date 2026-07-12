<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className, children, ...rest }: { class?: ClassValue; children?: import("svelte").Snippet } & Record<string, unknown> = $props();
</script>

<label class={cn("text-sm font-medium leading-none peer-disabled:cursor-not-allowed peer-disabled:opacity-70", className)} {...rest}>
  {@render children?.()}
</label>
