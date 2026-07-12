<script lang="ts">
  import { cn, formatCurrency, formatNumber, buildExposureMetrics } from "$lib/utils";
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "$lib/components/ui/card";
  import TrendingUp from "@lucide/svelte/icons/trending-up";
  import AlertTriangle from "@lucide/svelte/icons/alert-triangle";
  import Layers from "@lucide/svelte/icons/layers";
  import Info from "@lucide/svelte/icons/info";

  type Props = {
    totalFlags: number;
    openCount: number;
    resolvedCount: number;
    netVariance: number;
    batchCount: number;
    unassociatedCount?: number;
    unassociatedValue?: number;
    totalOverpaidAmount?: number;
    missingInFineract?: number;
    missingInGL?: number;
    overpayment?: number;
    informationalCount?: number;
    informationalValue?: number;
    glExcludedRowCount?: number;
    glExcludedSummary?: string;
  };

  let {
    totalFlags,
    openCount,
    resolvedCount,
    netVariance,
    batchCount,
    unassociatedCount = 0,
    unassociatedValue = 0,
    missingInFineract = 0,
    missingInGL = 0,
    overpayment = 0,
    informationalCount = 0,
    informationalValue = 0,
    glExcludedRowCount = 0,
    glExcludedSummary = 'None'
  }: Props = $props();

  const exposure = $derived(
    buildExposureMetrics({
      missingInFineract,
      missingInGL,
      overpayment: overpayment,
      unassociatedValue,
      unassociatedCount
    })
  );

  const showInformational = $derived(informationalCount > 0 || glExcludedRowCount > 0);
  const resolutionRate = $derived(
    resolvedCount + openCount > 0 ? Math.round((resolvedCount / (resolvedCount + openCount)) * 100) : 0
  );

  const breakdownRows = $derived([
    {
      label: 'Unmapped GL accounts',
      detail: 'No loan in Fineract file',
      value: exposure.unassociatedValue,
      show: exposure.unassociatedValue > 0
    },
    {
      label: 'Mapped accounts — missing in Fineract',
      detail: 'GL postings on known loan accounts',
      value: exposure.mappedMissingInFineract,
      show: exposure.mappedMissingInFineract > 0
    },
    {
      label: 'Missing in GL',
      detail: 'Fineract repayments not in GL',
      value: exposure.missingInGL,
      show: exposure.missingInGL > 0
    },
    {
      label: 'Overpayments',
      detail: 'Excess over total payable',
      value: exposure.overpayment,
      show: exposure.overpayment > 0
    }
  ].filter((row) => row.show));
</script>

<div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
  <Card>
    <CardHeader class="flex flex-row items-center justify-between space-y-0 pb-2">
      <CardTitle class="text-sm font-medium text-muted-foreground">Open Breaks</CardTitle>
      <div class={cn("rounded-sm p-2", "text-rose-600 bg-rose-50")}>
        <AlertTriangle class="size-4" />
      </div>
    </CardHeader>
    <CardContent>
      <div class="text-2xl font-bold tracking-tight">{formatNumber(openCount)}</div>
      <p class="text-xs text-muted-foreground mt-1">{formatNumber(totalFlags)} total flags in this view</p>
    </CardContent>
  </Card>

  <Card class="lg:col-span-2">
    <CardHeader class="pb-3">
      <CardTitle class="text-sm font-medium">Mismatch Exposure</CardTitle>
      <CardDescription class="text-xs">
        Gross unmatched amounts — GL-side and Fineract-side gaps are added, not netted against each other.
      </CardDescription>
    </CardHeader>
    <CardContent class="space-y-4">
      <div class="grid gap-4 sm:grid-cols-2">
        <div class="rounded-sm border bg-muted/30 px-4 py-3">
          <p class="text-xs font-medium text-muted-foreground">Loan-linked exposure</p>
          <p class="text-2xl font-bold tracking-tight mt-1">{formatCurrency(exposure.loanLinkedExposure)}</p>
          <p class="text-xs text-muted-foreground mt-1">Mapped accounts, Fineract-only gaps, and overpayments</p>
        </div>
        <div class="rounded-sm border bg-muted/30 px-4 py-3">
          <p class="text-xs font-medium text-muted-foreground">Unmapped GL</p>
          <p class="text-2xl font-bold tracking-tight mt-1">{formatCurrency(exposure.unassociatedValue)}</p>
          <p class="text-xs text-muted-foreground mt-1">
            {formatNumber(unassociatedCount)} accounts with no loan in Fineract
          </p>
        </div>
      </div>

      {#if breakdownRows.length > 0}
        <div class="space-y-2 border-t pt-3">
          <p class="text-xs font-medium text-muted-foreground">
            Total gross mismatch: {formatCurrency(netVariance || exposure.totalMismatch)}
          </p>
          <ul class="space-y-1.5">
            {#each breakdownRows as row}
              <li class="flex items-baseline justify-between gap-3 text-sm">
                <div class="min-w-0">
                  <span class="font-medium">{row.label}</span>
                  <span class="text-muted-foreground text-xs ml-1">· {row.detail}</span>
                </div>
                <span class="shrink-0 tabular-nums font-medium">{formatCurrency(row.value)}</span>
              </li>
            {/each}
          </ul>
        </div>
      {/if}
    </CardContent>
  </Card>

  {#if resolvedCount > 0}
    <Card>
      <CardHeader class="flex flex-row items-center justify-between space-y-0 pb-2">
        <CardTitle class="text-sm font-medium text-muted-foreground">Resolved</CardTitle>
        <div class={cn("rounded-sm p-2", "text-emerald-700 bg-emerald-50")}>
          <TrendingUp class="size-4" />
        </div>
      </CardHeader>
      <CardContent>
        <div class="text-2xl font-bold tracking-tight">{formatNumber(resolvedCount)}</div>
        <p class="text-xs text-muted-foreground mt-1">{resolutionRate}% resolution rate</p>
      </CardContent>
    </Card>
  {/if}

  {#if batchCount > 0}
    <Card>
      <CardHeader class="flex flex-row items-center justify-between space-y-0 pb-2">
        <CardTitle class="text-sm font-medium text-muted-foreground">Batches</CardTitle>
        <div class={cn("rounded-sm p-2", "text-primary bg-secondary")}>
          <Layers class="size-4" />
        </div>
      </CardHeader>
      <CardContent>
        <div class="text-2xl font-bold tracking-tight">{formatNumber(batchCount)}</div>
        <p class="text-xs text-muted-foreground mt-1">Immutable recon runs</p>
      </CardContent>
    </Card>
  {/if}

  {#if showInformational}
    <Card>
      <CardHeader class="flex flex-row items-center justify-between space-y-0 pb-2">
        <CardTitle class="text-sm font-medium text-muted-foreground">Excluded from mismatch</CardTitle>
        <div class={cn("rounded-sm p-2", "text-sky-700 bg-sky-50")}>
          <Info class="size-4" />
        </div>
      </CardHeader>
      <CardContent>
        <div class="text-2xl font-bold tracking-tight">{formatNumber(informationalCount)}</div>
        <p class="text-xs text-muted-foreground mt-1">
          {#if informationalCount > 0}
            {formatCurrency(informationalValue)} informational flags
          {/if}
          {#if glExcludedRowCount > 0}
            {informationalCount > 0 ? ' · ' : ''}{formatNumber(glExcludedRowCount)} GL rows skipped ({glExcludedSummary})
          {/if}
        </p>
      </CardContent>
    </Card>
  {/if}
</div>
