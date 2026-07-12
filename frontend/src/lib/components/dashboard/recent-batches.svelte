<script lang="ts">
  import { Badge } from "$lib/components/ui/badge";
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "$lib/components/ui/card";
  import DataTablePagination from "$lib/components/ui/data-table-pagination.svelte";
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "$lib/components/ui/table";
  import { paginateSlice } from "$lib/pagination";
  import type { Batch } from "$lib/api";

  let { batches }: { batches: Batch[] } = $props();

  let page = $state(1);
  let pageSize = $state(10);

  const visibleBatches = $derived(paginateSlice(batches, page, pageSize));

  function statusVariant(status: string) {
    if (status === "failed") return "destructive" as const;
    if (status === "finalized" || status === "recon_complete") return "default" as const;
    return "secondary" as const;
  }
</script>

<Card>
  <CardHeader>
    <CardTitle>Recent Batches</CardTitle>
    <CardDescription>Latest reconciliation runs and their status</CardDescription>
  </CardHeader>
  <CardContent class="space-y-0">
    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Batch</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Uploaded</TableHead>
            <TableHead class="text-right">Action</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {#each visibleBatches as batch}
            <TableRow>
              <TableCell class="font-mono text-xs">{batch.id.slice(0, 8)}…</TableCell>
              <TableCell><Badge variant={statusVariant(batch.status)}>{batch.status.replaceAll("_", " ")}</Badge></TableCell>
              <TableCell class="text-muted-foreground">{new Date(batch.uploaded_at).toLocaleString()}</TableCell>
              <TableCell class="text-right">
                <a href="/batches/{batch.id}" class="text-sm font-medium text-primary hover:underline">View</a>
              </TableCell>
            </TableRow>
          {:else}
            <TableRow>
              <TableCell colspan={4} class="text-muted-foreground">No batches yet.</TableCell>
            </TableRow>
          {/each}
        </TableBody>
      </Table>
    </div>
    <DataTablePagination bind:page bind:pageSize totalItems={batches.length} pageSizeOptions={[10, 25, 50]} />
  </CardContent>
</Card>
