<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  let { class: className }: { class?: ClassValue } = $props();
</script>

<div class={cn("relative w-full overflow-auto", className)}>
  <table class="w-full caption-bottom text-sm">
    <slot />
  </table>
</div>
