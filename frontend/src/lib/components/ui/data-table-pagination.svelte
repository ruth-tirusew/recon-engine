<script lang="ts">
  import { Button } from '$lib/components/ui/button';
  import { Label } from '$lib/components/ui/label';
  import { clampPage, pageItemRange, totalPages } from '$lib/pagination';
  import ChevronLeft from '@lucide/svelte/icons/chevron-left';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import ChevronsLeft from '@lucide/svelte/icons/chevrons-left';
  import ChevronsRight from '@lucide/svelte/icons/chevrons-right';

  let {
    page = $bindable(1),
    pageSize = $bindable(25),
    totalItems,
    loading = false,
    pageSizeOptions = [25, 50, 100]
  }: {
    page?: number;
    pageSize?: number;
    totalItems: number;
    loading?: boolean;
    pageSizeOptions?: number[];
  } = $props();

  const pages = $derived(totalPages(totalItems, pageSize));
  const range = $derived(pageItemRange(page, pageSize, totalItems));

  $effect(() => {
    const clamped = clampPage(page, totalItems, pageSize);
    if (clamped !== page) page = clamped;
  });

  function goTo(nextPage: number) {
    page = clampPage(nextPage, totalItems, pageSize);
  }

  function onPageSizeChange(event: Event) {
    const value = Number((event.currentTarget as HTMLSelectElement).value);
    if (!Number.isFinite(value) || value <= 0) return;
    pageSize = value;
    page = 1;
  }

  const selectClass =
    'flex h-9 rounded-sm border border-input bg-background px-3 py-1 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring';
</script>

<div
  class="flex flex-col gap-3 border-t pt-4 sm:flex-row sm:items-center sm:justify-between"
  aria-busy={loading}
>
  <p class="text-sm text-muted-foreground tabular-nums">
    {#if loading}
      Loading…
    {:else if totalItems === 0}
      0 rows
    {:else}
      {range.start.toLocaleString()}–{range.end.toLocaleString()} of {totalItems.toLocaleString()}
    {/if}
  </p>

  <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
    <div class="flex items-center gap-2">
      <Label for="rows-per-page" class="text-sm text-muted-foreground whitespace-nowrap">
        Rows per page
      </Label>
      <select
        id="rows-per-page"
        class="{selectClass} w-[5.5rem]"
        value={String(pageSize)}
        onchange={onPageSizeChange}
        disabled={loading || totalItems === 0}
      >
        {#each pageSizeOptions as size}
          <option value={size}>{size}</option>
        {/each}
      </select>
    </div>

    <p class="text-sm text-muted-foreground tabular-nums whitespace-nowrap">
      Page {page.toLocaleString()} of {pages.toLocaleString()}
    </p>

    <div class="flex items-center gap-1">
      <Button
        variant="outline"
        size="icon"
        class="size-8"
        onclick={() => goTo(1)}
        disabled={loading || page <= 1}
        aria-label="First page"
      >
        <ChevronsLeft class="size-4" />
      </Button>
      <Button
        variant="outline"
        size="icon"
        class="size-8"
        onclick={() => goTo(page - 1)}
        disabled={loading || page <= 1}
        aria-label="Previous page"
      >
        <ChevronLeft class="size-4" />
      </Button>
      <Button
        variant="outline"
        size="icon"
        class="size-8"
        onclick={() => goTo(page + 1)}
        disabled={loading || page >= pages}
        aria-label="Next page"
      >
        <ChevronRight class="size-4" />
      </Button>
      <Button
        variant="outline"
        size="icon"
        class="size-8"
        onclick={() => goTo(pages)}
        disabled={loading || page >= pages}
        aria-label="Last page"
      >
        <ChevronsRight class="size-4" />
      </Button>
    </div>
  </div>
</div>
