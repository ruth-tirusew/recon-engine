<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className, children }: { class?: ClassValue; children?: import("svelte").Snippet } = $props();
</script>

<p class={cn("text-sm text-muted-foreground", className)}>
  {@render children?.()}
</p>
