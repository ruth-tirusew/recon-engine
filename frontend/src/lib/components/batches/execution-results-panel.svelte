<script lang="ts">
  import type { ActionExecuteResult, ConnectionProfile } from '$lib/api';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';
  import {
    formatActionError,
    formatFineractCurl,
    type FineractActionPayload
  } from '$lib/utils';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Copy from '@lucide/svelte/icons/copy';

  let {
    results,
    profile
  }: {
    results: ActionExecuteResult[];
    profile: ConnectionProfile | null;
  } = $props();

  let page = $state(1);
  let pageSize = $state(25);
  let expanded = $state<Set<string>>(new Set());
  let copiedId = $state('');

  const visibleResults = $derived(paginateSlice(results, page, pageSize));

  function toggleRow(actionId: string) {
    const next = new Set(expanded);
    if (next.has(actionId)) next.delete(actionId);
    else next.add(actionId);
    expanded = next;
  }

  function payloadFor(row: ActionExecuteResult): FineractActionPayload | undefined {
    return row.payload_json as FineractActionPayload | undefined;
  }

  function loanIdFor(row: ActionExecuteResult): string {
    const payload = payloadFor(row);
    return row.loan_id || payload?.loan_id || '—';
  }

  function transactionIdFor(row: ActionExecuteResult): string {
    const payload = payloadFor(row);
    return payload?.transaction_id || '—';
  }

  async function copyCurl(actionId: string, curl: string) {
    try {
      await navigator.clipboard.writeText(curl);
      copiedId = actionId;
      setTimeout(() => {
        if (copiedId === actionId) copiedId = '';
      }, 1500);
    } catch {
      // ignore clipboard errors
    }
  }
</script>

<div class="rounded-md border">
  <Table>
    <TableHeader>
      <TableRow>
        <TableHead class="w-10"></TableHead>
        <TableHead>Action</TableHead>
        <TableHead>Loan</TableHead>
        <TableHead>Old Status</TableHead>
        <TableHead>New Status</TableHead>
        <TableHead>Error</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {#each visibleResults as row}
        {@const isOpen = expanded.has(row.action_id)}
        {@const curl = formatFineractCurl(payloadFor(row), profile)}
        <TableRow
          class="cursor-pointer hover:bg-muted/50"
          onclick={() => toggleRow(row.action_id)}
        >
          <TableCell class="text-muted-foreground">
            {#if isOpen}
              <ChevronDown class="size-4" />
            {:else}
              <ChevronRight class="size-4" />
            {/if}
          </TableCell>
          <TableCell class="font-mono text-xs">{row.action_id.slice(0, 8)}</TableCell>
          <TableCell class="font-mono text-xs">{loanIdFor(row)}</TableCell>
          <TableCell>{row.old_status}</TableCell>
          <TableCell>
            <Badge variant={row.new_status === 'failed' || row.new_status === 'unknown' ? 'destructive' : 'secondary'}>
              {row.new_status}
            </Badge>
          </TableCell>
          <TableCell class="max-w-xs truncate text-xs text-destructive" title={formatActionError(row.error)}>
            {formatActionError(row.error) || '—'}
          </TableCell>
        </TableRow>
        {#if isOpen}
          <TableRow class="bg-muted/30 hover:bg-muted/30">
            <TableCell colspan={6} class="p-0">
              <div class="space-y-4 border-t px-4 py-4">
                <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                  <div>
                    <div class="text-xs text-muted-foreground">Loan ID</div>
                    <div class="font-mono text-sm">{loanIdFor(row)}</div>
                  </div>
                  <div>
                    <div class="text-xs text-muted-foreground">Transaction ID</div>
                    <div class="font-mono text-sm">{transactionIdFor(row)}</div>
                  </div>
                  <div>
                    <div class="text-xs text-muted-foreground">Action type</div>
                    <div class="text-sm">{row.action_type ?? '—'}</div>
                  </div>
                  <div>
                    <div class="text-xs text-muted-foreground">Flag</div>
                    <a href="/flags/{row.flag_id}" class="font-mono text-sm text-primary hover:underline" onclick={(e) => e.stopPropagation()}>
                      {row.flag_id.slice(0, 8)}…
                    </a>
                  </div>
                </div>

                <div class="space-y-2">
                  <div class="flex items-center justify-between gap-3">
                    <div class="text-xs font-medium text-muted-foreground">Fineract curl (Fineract 1.8.x adjust)</div>
                    <Button
                      variant="outline"
                      size="sm"
                      onclick={(e) => {
                        e.stopPropagation();
                        void copyCurl(row.action_id, curl);
                      }}
                    >
                      <Copy class="size-3.5" />
                      {copiedId === row.action_id ? 'Copied' : 'Copy curl'}
                    </Button>
                  </div>
                  <pre class="overflow-x-auto rounded-sm border bg-background p-3 text-xs leading-relaxed">{curl}</pre>
                </div>

                {#if row.payload_json}
                  <div class="space-y-2">
                    <div class="text-xs font-medium text-muted-foreground">Request payload</div>
                    <pre class="overflow-x-auto rounded-sm border bg-background p-3 text-xs">{JSON.stringify(row.payload_json, null, 2)}</pre>
                  </div>
                {/if}
              </div>
            </TableCell>
          </TableRow>
        {/if}
      {/each}
    </TableBody>
  </Table>
</div>
<DataTablePagination bind:page bind:pageSize totalItems={results.length} pageSizeOptions={[25, 50, 100]} />
