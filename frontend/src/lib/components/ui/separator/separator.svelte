<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<div class={cn("shrink-0 bg-border h-[1px] w-full", className)} role="separator"></div>
