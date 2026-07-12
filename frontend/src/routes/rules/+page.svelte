<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type AutomationRule } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';

  let rules = $state<AutomationRule[]>([]);
  let preview: { count: number; requires_approval: boolean } | null = null;
  let error = '';
  let page = $state(1);
  let pageSize = $state(25);

  const visibleRules = $derived(paginateSlice(rules, page, pageSize));

  onMount(async () => {
    try {
      rules = await api<AutomationRule[]>('/api/v1/rules');
    } catch (e) {
      error = e instanceof Error ? e.message : 'Load failed';
    }
  });

  async function previewRule(id: string) {
    preview = await api(`/api/v1/rules/${id}/preview`);
  }
</script>

<div class="space-y-6">
  <div>
    <h1 class="text-3xl font-bold tracking-tight">Automation Rules</h1>
    <p class="text-muted-foreground mt-1">Bulk rules are disabled by default. Reversals and loan corrections always require approval.</p>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}

  <Card>
    <CardHeader>
      <CardTitle>Rule Registry</CardTitle>
      <CardDescription>Preview affected flags before enabling any automation.</CardDescription>
    </CardHeader>
    <CardContent class="space-y-0">
      <div class="rounded-md border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Issue Type</TableHead>
              <TableHead>Approval</TableHead>
              <TableHead>Enabled</TableHead>
              <TableHead></TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {#each visibleRules as r}
              <TableRow>
                <TableCell class="font-medium">{r.name}</TableCell>
                <TableCell>{r.issue_type}</TableCell>
                <TableCell><Badge variant={r.requires_approval ? 'destructive' : 'secondary'}>{r.requires_approval ? 'Required' : 'Optional'}</Badge></TableCell>
                <TableCell><Badge variant={r.enabled ? 'default' : 'outline'}>{r.enabled ? 'On' : 'Off'}</Badge></TableCell>
                <TableCell><Button variant="outline" size="sm" onclick={() => previewRule(r.id)}>Preview</Button></TableCell>
              </TableRow>
            {:else}
              <TableRow><TableCell colspan={5} class="text-muted-foreground">No rules configured.</TableCell></TableRow>
            {/each}
          </TableBody>
        </Table>
      </div>
      <DataTablePagination bind:page bind:pageSize totalItems={rules.length} />
    </CardContent>
  </Card>

  {#if preview}
    <Card>
      <CardHeader>
        <CardTitle>Bulk Preview</CardTitle>
        <CardDescription>{preview.count} flags matched · Approval required: {preview.requires_approval ? 'Yes' : 'No'}</CardDescription>
      </CardHeader>
    </Card>
  {/if}
</div>
