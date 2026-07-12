<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className, children }: { class?: ClassValue; children?: import("svelte").Snippet } = $props();
</script>

<div class={cn("flex flex-col space-y-1.5 p-6", className)}>
  {@render children?.()}
</div>