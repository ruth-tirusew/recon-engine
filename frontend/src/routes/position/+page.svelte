<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type CumulativePosition, type AgingBucket } from '$lib/api';
  import StatCards from '$lib/components/dashboard/stat-cards.svelte';
  import IssueBreakdown from '$lib/components/dashboard/issue-breakdown.svelte';
  import AgingPanel from '$lib/components/dashboard/aging-panel.svelte';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { issueLabels, splitVarianceMetrics } from '$lib/utils';

  let cumulative = $state<CumulativePosition[]>([]);
  let aging = $state<AgingBucket[]>([]);
  let loading = $state(true);
  let error = $state('');
  let positionPage = $state(1);
  let positionPageSize = $state(25);

  const paginatedCumulative = $derived(paginateSlice(cumulative, positionPage, positionPageSize));

  const totals = $derived(() => {
    const openCount = cumulative.reduce((s, c) => s + c.open_count, 0);
    const variance = splitVarianceMetrics(cumulative);
    return {
      openCount,
      ...variance,
      issueItems: cumulative.map((c) => ({ code: c.issue_code, count: c.open_count, value: c.open_value })).sort((a, b) => b.value - a.value)
    };
  });

  onMount(async () => {
    loading = true;
    error = '';
    try {
      [cumulative, aging] = await Promise.all([
        api<CumulativePosition[]>('/api/v1/position/cumulative'),
        api<AgingBucket[]>('/api/v1/position/aging')
      ]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load position data';
    } finally {
      loading = false;
    }
  });
</script>

<div class="space-y-6">
  <div>
    <h1 class="text-3xl font-bold tracking-tight">Position & Aging</h1>
    <p class="text-muted-foreground mt-1">Cumulative unresolved exposure and break aging across all batches.</p>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}

  {#if loading}
    <Skeleton class="h-32" />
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
      batchCount={0}
    />

    <IssueBreakdown items={totals().issueItems} title="Cumulative Exposure" description="Open value by issue type" />
    <AgingPanel buckets={aging} />

    <Card>
      <CardHeader>
        <CardTitle>Detailed Position</CardTitle>
        <CardDescription>Issue-level open counts, values, and oldest break age</CardDescription>
      </CardHeader>
      <CardContent class="space-y-0">
        <div class="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Issue Type</TableHead>
                <TableHead class="text-right">Open Count</TableHead>
                <TableHead class="text-right">Open Value</TableHead>
                <TableHead class="text-right">Oldest (days)</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each paginatedCumulative as row}
                <TableRow>
                  <TableCell>{issueLabels[row.issue_code] ?? row.issue_code}</TableCell>
                  <TableCell class="text-right tabular-nums">{row.open_count.toLocaleString()}</TableCell>
                  <TableCell class="text-right tabular-nums">{row.open_value.toLocaleString(undefined, { maximumFractionDigits: 0 })}</TableCell>
                  <TableCell class="text-right tabular-nums">{row.oldest_days}</TableCell>
                </TableRow>
              {:else}
                <TableRow><TableCell colspan={4} class="text-muted-foreground">No open exposure.</TableCell></TableRow>
              {/each}
            </TableBody>
          </Table>
        </div>
        <DataTablePagination
          bind:page={positionPage}
          bind:pageSize={positionPageSize}
          totalItems={cumulative.length}
        />
      </CardContent>
    </Card>
  {/if}
</div>
