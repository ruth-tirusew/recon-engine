<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type Batch, type CumulativePosition, type AgingBucket } from '$lib/api';
  import { splitVarianceMetrics } from '$lib/utils';
  import StatCards from '$lib/components/dashboard/stat-cards.svelte';
  import IssueBreakdown from '$lib/components/dashboard/issue-breakdown.svelte';
  import AgingPanel from '$lib/components/dashboard/aging-panel.svelte';
  import RecentBatches from '$lib/components/dashboard/recent-batches.svelte';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { Button } from '$lib/components/ui/button';
  import Upload from '@lucide/svelte/icons/upload';
  import ArrowRight from '@lucide/svelte/icons/arrow-right';

  let loading = $state(true);
  let batches = $state<Batch[]>([]);
  let cumulative = $state<CumulativePosition[]>([]);
  let aging = $state<AgingBucket[]>([]);

  const totals = $derived(() => {
    const openCount = cumulative.reduce((s, c) => s + c.open_count, 0);
    const variance = splitVarianceMetrics(cumulative);
    const issueItems = cumulative.map((c) => ({
      code: c.issue_code,
      count: c.open_count,
      value: c.open_value
    })).sort((a, b) => b.count - a.count);
    return { openCount, ...variance, issueItems };
  });

  onMount(async () => {
    try {
      [batches, cumulative, aging] = await Promise.all([
        api<Batch[]>('/api/v1/batches'),
        api<CumulativePosition[]>('/api/v1/position/cumulative'),
        api<AgingBucket[]>('/api/v1/position/aging')
      ]);
    } finally {
      loading = false;
    }
  });
</script>

<div class="space-y-6">
  <div class="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
    <div>
      <h1 class="text-2xl font-bold tracking-tight sm:text-3xl">Reconciliation Dashboard</h1>
      <p class="text-muted-foreground mt-1 max-w-xl text-sm">
        Live view of open breaks, variance exposure, and batch activity across GL and Fineract.
      </p>
    </div>
    <Button href="/upload" class="w-fit shrink-0">
      <Upload />
      New Batch
    </Button>
  </div>

  {#if loading}
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
      {#each Array(4) as _}
        <Skeleton class="h-32" />
      {/each}
    </div>
    <Skeleton class="h-80" />
    <Skeleton class="h-80" />
  {:else}
    <StatCards
      totalFlags={totals().openCount}
      openCount={totals().openCount}
      resolvedCount={0}
      netVariance={totals().netVariance}
      unassociatedCount={totals().unassociatedCount}
      unassociatedValue={totals().unassociatedValue}
      totalOverpaidAmount={totals().totalOverpaidAmount}
      missingInFineract={totals().missingInFineract}
      missingInGL={totals().missingInGL}
      overpayment={totals().overpayment}
      batchCount={batches.length}
    />

    <IssueBreakdown items={totals().issueItems} />

    <AgingPanel buckets={aging} />

    <RecentBatches {batches} />

    <Card>
      <CardHeader>
        <CardTitle>Exposure Summary</CardTitle>
        <CardDescription>Top issue types by open value</CardDescription>
      </CardHeader>
      <CardContent class="space-y-4">
        {#each totals().issueItems.slice(0, 5) as item, i}
          <div class="flex items-center justify-between gap-3">
            <div class="flex items-center gap-3 min-w-0">
              <div class="flex size-8 shrink-0 items-center justify-center rounded-full bg-muted text-xs font-semibold">
                {i + 1}
              </div>
              <div class="min-w-0">
                <div class="truncate text-sm font-medium">{item.code.replaceAll('_', ' ')}</div>
                <div class="text-xs text-muted-foreground">{item.count.toLocaleString()} open flags</div>
              </div>
            </div>
            <div class="text-sm font-semibold tabular-nums">{item.value.toLocaleString(undefined, { maximumFractionDigits: 0 })}</div>
          </div>
        {:else}
          <p class="text-sm text-muted-foreground">No exposure recorded yet.</p>
        {/each}
        <Button variant="outline" href="/position" class="w-full sm:w-auto">
          View full position
          <ArrowRight />
        </Button>
      </CardContent>
    </Card>
  {/if}
</div>
