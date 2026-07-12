<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className, children }: { class?: ClassValue; children?: import("svelte").Snippet } = $props();
</script>

<div class={cn("font-semibold leading-none tracking-tight", className)}>
  {@render children?.()}
</div>