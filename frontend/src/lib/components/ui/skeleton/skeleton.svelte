<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<div class={cn("animate-pulse rounded-sm bg-muted", className)}></div>
