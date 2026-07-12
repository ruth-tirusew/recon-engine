<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className, children }: { class?: ClassValue; children?: import("svelte").Snippet } = $props();
</script>

<div class={cn("p-6 pt-0", className)}>
  {@render children?.()}
</div>