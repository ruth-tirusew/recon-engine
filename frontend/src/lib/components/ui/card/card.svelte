<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";

  let { class: className, children, ...restProps }: { class?: ClassValue; children?: import("svelte").Snippet } & Record<string, unknown> = $props();
</script>

<div class={cn("rounded-lg border bg-card text-card-foreground shadow-sm", className)} {...restProps}>
  {@render children?.()}
</div>