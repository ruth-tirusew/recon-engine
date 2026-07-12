<script lang="ts">
  import { cn, formatNumber, formatPercent, issueColors, issueLabels } from "$lib/utils";
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "$lib/components/ui/card";

  type Item = { code: string; count: number; value: number };

  let {
    items,
    title = "Issue Breakdown",
    description = "Open flags by issue type",
    activeCode = $bindable(""),
    onSelect
  }: {
    items: Item[];
    title?: string;
    description?: string;
    activeCode?: string;
    onSelect?: (code: string) => void;
  } = $props();

  const maxCount = $derived(Math.max(...items.map((i) => i.count), 1));
  const total = $derived(items.reduce((s, i) => s + i.count, 0));
  const showsUnmappedOverlap = $derived(
    items.some((i) => i.code === 'UNASSOCIATED_GL_ACCOUNT') &&
      items.some((i) => i.code === 'MISSING_IN_FINERACT')
  );

  function select(code: string) {
    activeCode = activeCode === code ? "" : code;
    onSelect?.(activeCode);
  }
</script>

<Card class="h-full">
  <CardHeader>
    <CardTitle>{title}</CardTitle>
    <CardDescription>{description}{#if activeCode} · filtering {issueLabels[activeCode] ?? activeCode}{/if}</CardDescription>
  </CardHeader>
  <CardContent class="space-y-4">
    {#if items.length === 0}
      <p class="text-sm text-muted-foreground">No open issues to display.</p>
    {:else}
      {#each items as item}
        <button type="button" class="w-full space-y-2 text-left" onclick={() => select(item.code)}>
          <div class="flex items-center justify-between text-sm">
            <div class="flex items-center gap-2">
              <span class={cn("size-2.5 rounded-full", issueColors[item.code] ?? "bg-slate-400")}></span>
              <span class={cn("font-medium", activeCode === item.code && "text-primary")}>{issueLabels[item.code] ?? item.code}</span>
            </div>
            <span class="text-muted-foreground tabular-nums">
              {formatNumber(item.count)} · {formatPercent(item.count, total)}
            </span>
          </div>
          <div class="h-2 rounded-full bg-muted overflow-hidden">
            <div
              class={cn("h-full rounded-full transition-all", issueColors[item.code] ?? "bg-slate-400", activeCode && activeCode !== item.code && "opacity-40")}
              style={`width: ${(item.count / maxCount) * 100}%`}
            ></div>
          </div>
        </button>
      {/each}
      {#if showsUnmappedOverlap}
        <p class="text-xs text-muted-foreground border-t pt-3">
          Unmapped GL amounts are included in Missing in Fineract — they are not added twice in mismatch exposure.
        </p>
      {/if}
    {/if}
  </CardContent>
</Card>
