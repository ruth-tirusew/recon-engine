<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<thead class={cn("[&_tr]:border-b", className)}>
  <slot />
</thead>
