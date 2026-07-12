<script lang="ts">
  import { onMount } from 'svelte';
  import { api, downloadExport, type Batch, type BulkReconResult, type ConnectionProfile } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { Label } from '$lib/components/ui/label';
  import Upload from '@lucide/svelte/icons/upload';
  import Play from '@lucide/svelte/icons/play';

  let batches = $state<Batch[]>([]);
  let profiles = $state<ConnectionProfile[]>([]);
  let loading = $state(true);
  let running = $state(false);
  let error = $state('');
  let message = $state('');

  let statusFilter = $state('');
  let profileFilter = $state('');
  let uploadedAfter = $state('');
  let uploadedBefore = $state('');
  let selected = $state<Set<string>>(new Set());
  let batchPage = $state(1);
  let batchPageSize = $state(25);

  const filteredBatches = $derived(
    batches.filter((b) => {
      if (statusFilter && b.status !== statusFilter) return false;
      if (profileFilter && b.connection_profile_id !== profileFilter) return false;
      if (uploadedAfter) {
        const after = new Date(uploadedAfter);
        if (new Date(b.uploaded_at) < after) return false;
      }
      if (uploadedBefore) {
        const before = new Date(uploadedBefore);
        before.setHours(23, 59, 59, 999);
        if (new Date(b.uploaded_at) > before) return false;
      }
      return true;
    })
  );

  const paginatedBatches = $derived(paginateSlice(filteredBatches, batchPage, batchPageSize));

  const allPageSelected = $derived(
    paginatedBatches.length > 0 && paginatedBatches.every((b) => selected.has(b.id))
  );

  const runnableSelected = $derived(
    [...selected].filter((id) => {
      const b = batches.find((x) => x.id === id);
      return b && (b.status === 'validated' || b.status === 'recon_complete');
    })
  );

  async function loadBatches() {
    loading = true;
    error = '';
    try {
      const params = new URLSearchParams();
      if (statusFilter) params.set('status', statusFilter);
      if (profileFilter) params.set('profile_id', profileFilter);
      if (uploadedAfter) params.set('uploaded_after', uploadedAfter);
      if (uploadedBefore) params.set('uploaded_before', uploadedBefore);
      const query = params.toString() ? `?${params}` : '';
      batches = await api<Batch[]>(`/api/v1/batches${query}`);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load batches';
    } finally {
      loading = false;
    }
  }

  onMount(async () => {
    try {
      profiles = (await api<ConnectionProfile[]>('/api/v1/profiles')) ?? [];
    } catch {
      profiles = [];
    }
    await loadBatches();
  });

  function applyFilters() {
    selected = new Set();
    batchPage = 1;
    void loadBatches();
  }

  function toggleSelect(id: string) {
    const next = new Set(selected);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    selected = next;
  }

  function toggleSelectAll() {
    if (allPageSelected) {
      const next = new Set(selected);
      for (const b of paginatedBatches) next.delete(b.id);
      selected = next;
    } else {
      const next = new Set(selected);
      for (const b of paginatedBatches) next.add(b.id);
      selected = next;
    }
  }

  async function runSelectedRecon() {
    if (runnableSelected.length === 0) return;
    running = true;
    error = '';
    message = '';
    try {
      const result = await api<BulkReconResult>('/api/v1/batches/run-recon', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ batch_ids: runnableSelected })
      });
      let ok = 0;
      let failed = 0;
      for (const r of result.results) {
        if (r.status === 'recon_complete') {
          ok++;
          if (r.changes_export_id) {
            await downloadExport(r.changes_export_id, `changes-${r.batch_id.slice(0, 8)}.csv`);
          }
        } else {
          failed++;
        }
      }
      message = `Recon complete — ${ok} succeeded, ${failed} failed`;
      selected = new Set();
      await loadBatches();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Bulk recon failed';
    } finally {
      running = false;
    }
  }

  function statusVariant(status: string) {
    if (status === 'failed') return 'destructive' as const;
    if (status === 'finalized' || status === 'recon_complete') return 'default' as const;
    return 'secondary' as const;
  }
</script>

<div class="space-y-6">
  <div class="flex items-end justify-between gap-4">
    <div>
      <h1 class="text-3xl font-bold tracking-tight">Batches</h1>
      <p class="text-muted-foreground mt-1">Filter, select, and run reconciliation on specific batches.</p>
    </div>
    <Button href="/upload"><Upload /> New Batch</Button>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  <Card>
    <CardHeader>
      <CardTitle>Filters</CardTitle>
      <CardDescription>Only selected batches in the filtered list are run.</CardDescription>
    </CardHeader>
    <CardContent class="grid gap-4 md:grid-cols-4">
      <div class="space-y-2">
        <Label for="status">Status</Label>
        <select
          id="status"
          bind:value={statusFilter}
          class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm"
        >
          <option value="">All statuses</option>
          <option value="validated">validated</option>
          <option value="recon_complete">recon_complete</option>
          <option value="finalized">finalized</option>
          <option value="failed">failed</option>
        </select>
      </div>
      <div class="space-y-2">
        <Label for="profile">Profile</Label>
        <select
          id="profile"
          bind:value={profileFilter}
          class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm"
        >
          <option value="">All profiles</option>
          {#each profiles as p}
            <option value={p.id}>{p.name}</option>
          {/each}
        </select>
      </div>
      <div class="space-y-2">
        <Label for="after">Uploaded after</Label>
        <input id="after" type="date" bind:value={uploadedAfter} class="flex h-9 w-full rounded-sm border border-input px-3 text-sm" />
      </div>
      <div class="space-y-2">
        <Label for="before">Uploaded before</Label>
        <input id="before" type="date" bind:value={uploadedBefore} class="flex h-9 w-full rounded-sm border border-input px-3 text-sm" />
      </div>
      <div class="md:col-span-4 flex flex-wrap gap-2">
        <Button variant="outline" onclick={applyFilters}>Apply filters</Button>
        <Button onclick={runSelectedRecon} disabled={running || runnableSelected.length === 0}>
          <Play class="size-4" />
          {running ? 'Running…' : `Run Recon (${runnableSelected.length})`}
        </Button>
      </div>
    </CardContent>
  </Card>

  <Card>
    <CardHeader>
      <CardTitle>Filtered Batches</CardTitle>
      <CardDescription>{filteredBatches.length} shown · {selected.size} selected</CardDescription>
    </CardHeader>
    <CardContent class="space-y-0">
      {#if loading}
        <Skeleton class="h-48" />
      {:else}
        <div class="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-10">
                  <input type="checkbox" checked={allPageSelected} onchange={toggleSelectAll} aria-label="Select all on this page" />
                </TableHead>
                <TableHead>Batch ID</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Uploaded</TableHead>
                <TableHead class="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each paginatedBatches as b}
                <TableRow>
                  <TableCell>
                    <input type="checkbox" checked={selected.has(b.id)} onchange={() => toggleSelect(b.id)} aria-label="Select batch" />
                  </TableCell>
                  <TableCell class="font-mono text-xs">{b.id.slice(0, 8)}…</TableCell>
                  <TableCell><Badge variant={statusVariant(b.status)}>{b.status.replaceAll('_', ' ')}</Badge></TableCell>
                  <TableCell class="text-muted-foreground">{new Date(b.uploaded_at).toLocaleString()}</TableCell>
                  <TableCell class="text-right"><Button variant="ghost" size="sm" href="/batches/{b.id}">Open</Button></TableCell>
                </TableRow>
              {:else}
                <TableRow><TableCell colspan={5} class="text-muted-foreground">No batches match filters.</TableCell></TableRow>
              {/each}
            </TableBody>
          </Table>
        </div>
        <DataTablePagination bind:page={batchPage} bind:pageSize={batchPageSize} totalItems={filteredBatches.length} {loading} />
      {/if}
    </CardContent>
  </Card>
</div>
