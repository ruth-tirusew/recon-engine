<script lang="ts">
  import { cn, type ClassValue } from "$lib/utils";
  import type { HTMLInputAttributes } from "svelte/elements";

  let {
    class: className,
    value = $bindable<string | number>(),
    files = $bindable<FileList | null>(null),
    type,
    ...rest
  }: {
    class?: ClassValue;
    value?: string | number;
    files?: FileList | null;
    type?: HTMLInputAttributes["type"];
  } & HTMLInputAttributes = $props();

  const inputClass = cn(
    "flex h-9 w-full rounded-sm border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors file:border-0 file:bg-transparent file:text-sm file:font-medium placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50",
    className
  );
</script>

{#if type === "file"}
  <input class={inputClass} type="file" bind:files {...rest} />
{:else}
  <input class={inputClass} {type} bind:value {...rest} />
{/if}
