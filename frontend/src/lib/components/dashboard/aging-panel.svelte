<script lang="ts">
  import { formatCurrency, formatNumber, issueLabels } from "$lib/utils";
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "$lib/components/ui/card";
  import type { AgingBucket } from "$lib/api";

  let { buckets }: { buckets: AgingBucket[] } = $props();

  const grouped = $derived(() => {
    const map = new Map<string, { bucket: string; count: number; value: number }[]>();
    for (const b of buckets) {
      if (!map.has(b.issue_code)) map.set(b.issue_code, []);
      map.get(b.issue_code)!.push({ bucket: b.bucket, count: b.count, value: b.value });
    }
    return [...map.entries()].slice(0, 5);
  });

  const bucketOrder = ["0-7", "8-30", "30+"];
  const bucketColors: Record<string, string> = {
    "0-7": "bg-emerald-500",
    "8-30": "bg-amber-500",
    "30+": "bg-rose-500"
  };
</script>

<Card class="h-full">
  <CardHeader>
    <CardTitle>Aging Analysis</CardTitle>
    <CardDescription>Open breaks by transaction age — how long underlying discrepancies have been open</CardDescription>
  </CardHeader>
  <CardContent class="space-y-5">
    {#if buckets.length === 0}
      <p class="text-sm text-muted-foreground">No aging data available.</p>
    {:else}
      {#each grouped() as [code, rows]}
        {@const max = Math.max(...rows.map((r) => r.count), 1)}
        <div class="space-y-2">
          <div class="text-sm font-medium">{issueLabels[code] ?? code}</div>
          <div class="grid grid-cols-3 gap-2">
            {#each bucketOrder as bucket}
              {@const row = rows.find((r) => r.bucket === bucket)}
              <div class="rounded-sm border bg-muted/30 p-3">
                <div class="text-xs text-muted-foreground mb-1">{bucket} days</div>
                <div class="text-lg font-semibold tabular-nums">{formatNumber(row?.count ?? 0)}</div>
                <div class="mt-2 h-1.5 rounded-full bg-muted overflow-hidden">
                  <div
                    class="{bucketColors[bucket]} h-full rounded-full"
                    style={`width: ${((row?.count ?? 0) / max) * 100}%`}
                  ></div>
                </div>
                <div class="text-[11px] text-muted-foreground mt-1 tabular-nums">{formatCurrency(row?.value ?? 0)}</div>
              </div>
            {/each}
          </div>
        </div>
      {/each}
    {/if}
  </CardContent>
</Card>
