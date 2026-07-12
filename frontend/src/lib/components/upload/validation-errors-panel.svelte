<script lang="ts">
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '$lib/components/ui/card';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import { paginateSlice } from '$lib/pagination';
  import {
    downloadValidationErrorsCsv,
    summarizeValidationErrors,
    type ValidationError
  } from '$lib/validation-errors';
  import AlertTriangle from '@lucide/svelte/icons/alert-triangle';
  import Download from '@lucide/svelte/icons/download';

  let {
    errors,
    batchId
  }: {
    errors: ValidationError[];
    batchId?: string;
  } = $props();

  let page = $state(1);
  let pageSize = $state(50);

  $effect(() => {
    errors;
    page = 1;
  });

  const summary = $derived(summarizeValidationErrors(errors));
  const visibleErrors = $derived(paginateSlice(errors, page, pageSize));

  function download() {
    const suffix = batchId ? `-${batchId}` : '';
    downloadValidationErrorsCsv(errors, `validation-errors${suffix}.csv`);
  }
</script>

<Card class="border-destructive/30">
  <CardHeader>
    <CardTitle class="flex items-center gap-2 text-destructive">
      <AlertTriangle class="size-5" />
      {errors.length.toLocaleString()} validation {errors.length === 1 ? 'error' : 'errors'}
    </CardTitle>
    <CardDescription>
      No rows were stored. Fix the issues below and upload again.
      {#if batchId}
        Failed batch id: <span class="font-mono text-xs">{batchId}</span>
      {/if}
    </CardDescription>
  </CardHeader>
  <CardContent class="space-y-4">
    {#if summary.byMessage.length > 0}
      <div class="space-y-2">
        <p class="text-sm font-medium">Common issues</p>
        <div class="flex flex-wrap gap-2">
          {#each summary.byMessage as item}
            <Badge variant="outline" class="max-w-full whitespace-normal text-left">
              {item.message}
              <span class="ml-1 text-muted-foreground">({item.count.toLocaleString()})</span>
            </Badge>
          {/each}
        </div>
      </div>
    {/if}

    {#if summary.byColumn.length > 0}
      <div class="space-y-2">
        <p class="text-sm font-medium">By column</p>
        <div class="flex flex-wrap gap-2">
          {#each summary.byColumn as item}
            <Badge variant="secondary">
              {item.column}
              <span class="ml-1 text-muted-foreground">({item.count.toLocaleString()})</span>
            </Badge>
          {/each}
        </div>
      </div>
    {/if}

    <div class="flex flex-wrap items-center justify-end gap-2">
      <Button variant="outline" size="sm" onclick={download}>
        <Download class="size-4" />
        Download full report (CSV)
      </Button>
    </div>

    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead class="w-24">Row</TableHead>
            <TableHead class="w-40">Column</TableHead>
            <TableHead>Message</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {#each visibleErrors as err, i (i)}
            <TableRow>
              <TableCell class="font-mono text-xs">{err.row === 0 ? 'header' : err.row}</TableCell>
              <TableCell class="font-mono text-xs">{err.column || '—'}</TableCell>
              <TableCell class="text-sm">{err.message}</TableCell>
            </TableRow>
          {/each}
        </TableBody>
      </Table>
    </div>

    <DataTablePagination bind:page bind:pageSize totalItems={errors.length} pageSizeOptions={[25, 50, 100, 250]} />
  </CardContent>
</Card>
