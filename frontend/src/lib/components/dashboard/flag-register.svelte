<script lang="ts">
  import { cn, issueLabels, getLoanIdFromEvidence, statusLabels, statusBadgeVariant } from '$lib/utils';
  import { paginateSlice } from '$lib/pagination';
  import type { ReconFlag } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Label } from '$lib/components/ui/label';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import ArrowUpDown from '@lucide/svelte/icons/arrow-up-down';
  import ArrowUp from '@lucide/svelte/icons/arrow-up';
  import ArrowDown from '@lucide/svelte/icons/arrow-down';

  type SortField = 'issue_code' | 'status' | 'severity' | 'amount' | 'loan_id';
  type SortDir = 'asc' | 'desc';

  let {
    flags,
    issueFilter = $bindable(''),
    sortField = $bindable<SortField>('amount'),
    sortDir = $bindable<SortDir>('desc'),
    page = $bindable(1),
    pageSize = $bindable(100),
    totalCount = 0,
    issueTypeCounts = [] as { code: string; count: number }[],
    loading = false
  }: {
    flags: ReconFlag[];
    issueFilter?: string;
    sortField?: SortField;
    sortDir?: SortDir;
    page?: number;
    pageSize?: number;
    totalCount?: number;
    issueTypeCounts?: { code: string; count: number }[];
    loading?: boolean;
  } = $props();

  const serverPaginated = $derived(totalCount > 0);

  const issueTypes = $derived(() =>
    issueTypeCounts.length > 0
      ? issueTypeCounts
      : (() => {
          const counts = new Map<string, number>();
          for (const f of flags) {
            counts.set(f.issue_code, (counts.get(f.issue_code) ?? 0) + 1);
          }
          return [...counts.entries()]
            .map(([code, count]) => ({ code, count }))
            .sort((a, b) => b.count - a.count);
        })()
  );

  const severityRank: Record<string, number> = { high: 3, medium: 2, low: 1 };

  const displayed = $derived(() => {
    if (serverPaginated) {
      return flags;
    }

    let rows = issueFilter ? flags.filter((f) => f.issue_code === issueFilter) : [...flags];

    rows.sort((a, b) => {
      let cmp = 0;
      switch (sortField) {
        case 'issue_code':
          cmp = a.issue_code.localeCompare(b.issue_code);
          break;
        case 'status':
          cmp = a.status.localeCompare(b.status);
          break;
        case 'severity':
          cmp = (severityRank[a.severity] ?? 0) - (severityRank[b.severity] ?? 0);
          break;
        case 'loan_id':
          cmp = getLoanIdFromEvidence(a.evidence_json).localeCompare(getLoanIdFromEvidence(b.evidence_json));
          break;
        case 'amount':
          cmp = (a.amount ?? 0) - (b.amount ?? 0);
          break;
      }
      return sortDir === 'asc' ? cmp : -cmp;
    });

    return rows;
  });

  const paginationTotal = $derived(serverPaginated ? totalCount : displayed().length);
  const visible = $derived(
    serverPaginated ? displayed() : paginateSlice(displayed(), page, pageSize)
  );

  function toggleSort(field: SortField) {
    if (sortField === field) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
      sortField = field;
      sortDir = field === 'amount' ? 'desc' : 'asc';
    }
    page = 1;
  }

  function sortIcon(field: SortField) {
    if (sortField !== field) return ArrowUpDown;
    return sortDir === 'asc' ? ArrowUp : ArrowDown;
  }

  function severityVariant(severity: string) {
    if (severity === 'high') return 'destructive' as const;
    if (severity === 'medium') return 'secondary' as const;
    return 'outline' as const;
  }

  function clearFilters() {
    issueFilter = '';
    page = 1;
  }

  function setIssueFilter(code: string) {
    issueFilter = issueFilter === code ? '' : code;
    page = 1;
  }
</script>

<Card>
  <CardHeader>
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <CardTitle>Flag Register</CardTitle>
          <CardDescription>
            {paginationTotal.toLocaleString()} items
            {#if issueFilter}
              · filtered to {issueLabels[issueFilter] ?? issueFilter}
            {/if}
            · sorted by {sortField.replace('_', ' ')} ({sortDir})
            {#if loading} · loading…{/if}
          </CardDescription>
        </div>
        {#if issueFilter}
          <Button variant="outline" size="sm" onclick={clearFilters} class="w-fit">Clear filter</Button>
        {/if}
      </div>

      <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
        <div class="grid w-full gap-2 sm:max-w-xs">
          <Label for="issue-filter">Issue type</Label>
          <select
            id="issue-filter"
            bind:value={issueFilter}
            onchange={() => (page = 1)}
            class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <option value="">All issue types ({paginationTotal.toLocaleString()})</option>
            {#each issueTypes() as type}
              <option value={type.code}>
                {issueLabels[type.code] ?? type.code} ({type.count.toLocaleString()})
              </option>
            {/each}
          </select>
        </div>
        <div class="flex flex-wrap gap-2">
          {#each issueTypes().slice(0, 4) as type}
            <Button
              variant={issueFilter === type.code ? 'default' : 'outline'}
              size="sm"
              onclick={() => setIssueFilter(type.code)}
            >
              {issueLabels[type.code] ?? type.code}
            </Button>
          {/each}
        </div>
      </div>
    </div>
  </CardHeader>
  <CardContent class="space-y-0">
    <div class="rounded-md border">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>
              {@const IssueSortIcon = sortIcon('issue_code')}
              <button type="button" class="inline-flex items-center gap-1 hover:text-foreground" onclick={() => toggleSort('issue_code')}>
                Issue {#if sortField === 'issue_code'}<IssueSortIcon class="size-3.5" />{:else}<ArrowUpDown class="size-3.5 opacity-50" />{/if}
              </button>
            </TableHead>
            <TableHead>
              {@const StatusSortIcon = sortIcon('status')}
              <button type="button" class="inline-flex items-center gap-1 hover:text-foreground" onclick={() => toggleSort('status')}>
                Status {#if sortField === 'status'}<StatusSortIcon class="size-3.5" />{:else}<ArrowUpDown class="size-3.5 opacity-50" />{/if}
              </button>
            </TableHead>
            <TableHead>
              {@const SeveritySortIcon = sortIcon('severity')}
              <button type="button" class="inline-flex items-center gap-1 hover:text-foreground" onclick={() => toggleSort('severity')}>
                Severity {#if sortField === 'severity'}<SeveritySortIcon class="size-3.5" />{:else}<ArrowUpDown class="size-3.5 opacity-50" />{/if}
              </button>
            </TableHead>
            <TableHead class="text-right">
              {@const AmountSortIcon = sortIcon('amount')}
              <button type="button" class="inline-flex items-center gap-1 hover:text-foreground ml-auto" onclick={() => toggleSort('amount')}>
                Amount {#if sortField === 'amount'}<AmountSortIcon class="size-3.5" />{:else}<ArrowUpDown class="size-3.5 opacity-50" />{/if}
              </button>
            </TableHead>
            <TableHead>
              {@const LoanSortIcon = sortIcon('loan_id')}
              <button type="button" class="inline-flex items-center gap-1 hover:text-foreground" onclick={() => toggleSort('loan_id')}>
                Loan ID {#if sortField === 'loan_id'}<LoanSortIcon class="size-3.5" />{:else}<ArrowUpDown class="size-3.5 opacity-50" />{/if}
              </button>
            </TableHead>
            <TableHead></TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {#each visible as f (f.id)}
            <TableRow>
              <TableCell>
                <button
                  type="button"
                  class="text-left hover:underline"
                  onclick={() => setIssueFilter(f.issue_code)}
                >
                  {issueLabels[f.issue_code] ?? f.issue_code}
                </button>
              </TableCell>
              <TableCell><Badge variant={statusBadgeVariant(f.status)}>{statusLabels[f.status] ?? f.status}</Badge></TableCell>
              <TableCell><Badge variant={severityVariant(f.severity)}>{f.severity}</Badge></TableCell>
              <TableCell class="text-right tabular-nums">{f.amount?.toLocaleString() ?? '—'}</TableCell>
              <TableCell class="font-mono text-xs">{getLoanIdFromEvidence(f.evidence_json) || '—'}</TableCell>
              <TableCell class="text-right"><Button variant="ghost" size="sm" href="/flags/{f.id}">Detail</Button></TableCell>
            </TableRow>
          {:else}
            <TableRow>
              <TableCell colspan={6} class="text-muted-foreground">
                {loading ? 'Loading flags…' : issueFilter ? 'No flags match this issue type.' : 'No flags in this batch.'}
              </TableCell>
            </TableRow>
          {/each}
        </TableBody>
      </Table>
    </div>

    <DataTablePagination bind:page bind:pageSize totalItems={paginationTotal} {loading} />
  </CardContent>
</Card>
