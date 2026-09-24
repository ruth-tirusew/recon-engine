<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type ColumnMapping, type RowSource, type SourceSchema } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Button } from '$lib/components/ui/button';
  import { Input } from '$lib/components/ui/input';
  import { Label } from '$lib/components/ui/label';
  import { Badge } from '$lib/components/ui/badge';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import { readCsvHeader, suggestColumn } from '$lib/csv-header';

  let schemas = $state<SourceSchema[]>([]);
  let mappings = $state<ColumnMapping[]>([]);
  let loading = $state(true);
  let error = $state('');
  let message = $state('');

  let showForm = $state(false);
  let editingId = $state<string | null>(null);
  let name = $state('');
  let source = $state<RowSource>('GL');
  let isDefault = $state(false);
  let columns = $state<Record<string, string>>({});
  let defaults = $state<Record<string, string>>({});
  let sampleHeaders = $state<string[]>([]);
  let sampleFile = $state<FileList | null>(null);
  let confirmDeleteId = $state<string | null>(null);

  const schema = $derived(schemas.find((s) => s.source === source));
  const sourceLabel = (src: RowSource) => schemas.find((s) => s.source === src)?.label ?? src;
  // Alternative headers for one field are edited as "A | B".
  const splitHeaders = (v: string) => v.split('|').map((h) => h.trim()).filter(Boolean);
  const usedHeaders = $derived(new Set(Object.values(columns).flatMap(splitHeaders).map((h) => h.toLowerCase())));
  const unmappedHeaders = $derived(sampleHeaders.filter((h) => !usedHeaders.has(h.trim().toLowerCase())));

  async function load() {
    loading = true;
    error = '';
    try {
      [schemas, mappings] = await Promise.all([
        api<SourceSchema[]>('/api/v1/mappings/schema'),
        api<ColumnMapping[]>('/api/v1/mappings')
      ]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load mappings';
    } finally {
      loading = false;
    }
  }

  onMount(load);

  function resetForm() {
    editingId = null;
    name = '';
    source = 'GL';
    isDefault = false;
    columns = {};
    defaults = {};
    sampleHeaders = [];
    sampleFile = null;
  }

  function startCreate() {
    resetForm();
    showForm = true;
    message = '';
    error = '';
  }

  function startEdit(m: ColumnMapping) {
    editingId = m.id;
    name = m.name;
    source = m.source;
    isDefault = m.is_default;
    columns = Object.fromEntries(Object.entries(m.columns ?? {}).map(([k, v]) => [k, v.join(' | ')]));
    defaults = { ...(m.defaults ?? {}) };
    sampleHeaders = [];
    sampleFile = null;
    showForm = true;
    message = '';
    error = '';
  }

  function cancelForm() {
    showForm = false;
    resetForm();
  }

  function onSourceChange() {
    columns = {};
    defaults = {};
    applySuggestions();
  }

  async function onSampleChange(e: Event) {
    const file = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!file) return;
    try {
      sampleHeaders = await readCsvHeader(file);
      applySuggestions();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not read CSV header';
    }
  }

  // Fill only empty fields so manual choices are never overwritten.
  function applySuggestions() {
    if (!schema || sampleHeaders.length === 0) return;
    const next = { ...columns };
    for (const f of schema.fields) {
      if (next[f.key]?.trim()) continue;
      const match = suggestColumn(f, sampleHeaders);
      if (match) next[f.key] = match;
    }
    columns = next;
  }

  function clean(record: Record<string, string>): Record<string, string> {
    return Object.fromEntries(
      Object.entries(record)
        .map(([k, v]) => [k, v.trim()])
        .filter(([, v]) => v)
    );
  }

  async function save() {
    error = '';
    message = '';
    if (!name.trim()) {
      error = 'Name is required';
      return;
    }
    const mappedColumns = Object.fromEntries(
      Object.entries(columns)
        .map(([k, v]) => [k, splitHeaders(v)] as const)
        .filter(([, v]) => v.length > 0)
    );
    const body = { name: name.trim(), source, is_default: isDefault, columns: mappedColumns, defaults: clean(defaults) };
    try {
      await api(editingId ? `/api/v1/mappings/${editingId}` : '/api/v1/mappings', {
        method: editingId ? 'PUT' : 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      message = editingId ? 'Mapping updated' : 'Mapping created';
      showForm = false;
      resetForm();
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to save mapping';
    }
  }

  async function remove(id: string) {
    error = '';
    message = '';
    try {
      const res = await fetch(`/api/v1/mappings/${id}`, { method: 'DELETE' });
      if (!res.ok && res.status !== 404) throw new Error(`Delete failed (${res.status})`);
      message = 'Mapping deleted';
      confirmDeleteId = null;
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to delete mapping';
    }
  }

  function mappedCount(m: ColumnMapping) {
    return Object.keys(m.columns ?? {}).length;
  }
</script>

<div class="space-y-6">
  <div class="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
    <div>
      <h1 class="text-3xl font-bold tracking-tight">Column Mappings</h1>
      <p class="text-muted-foreground mt-1">
        Tell the engine which CSV column feeds each field, so new export formats work without code changes.
      </p>
    </div>
    <Button onclick={() => (showForm ? cancelForm() : startCreate())}>{showForm ? 'Cancel' : 'New Mapping'}</Button>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  {#if showForm && schema}
    <Card>
      <CardHeader>
        <CardTitle>{editingId ? 'Edit Mapping' : 'Create Mapping'}</CardTitle>
        <CardDescription>
          Header names match case-insensitively. Separate alternative headers with <span class="font-mono">|</span> — the first
          non-empty one wins per row. Leave a column blank to use a header named exactly like the field.
        </CardDescription>
      </CardHeader>
      <CardContent class="space-y-6">
        <div class="grid gap-4 sm:grid-cols-3">
          <div class="space-y-2"><Label for="m-name">Name</Label><Input id="m-name" bind:value={name} placeholder="Bank X GL export" /></div>
          <div class="space-y-2">
            <Label for="m-source">File type</Label>
            <select
              id="m-source"
              bind:value={source}
              onchange={onSourceChange}
              class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm"
            >
              {#each schemas as s}<option value={s.source}>{s.label}</option>{/each}
            </select>
          </div>
          <div class="space-y-2">
            <Label for="m-sample">Sample CSV (optional)</Label>
            <Input id="m-sample" type="file" accept=".csv" bind:files={sampleFile} onchange={onSampleChange} />
          </div>
        </div>

        <label class="flex items-center gap-2 text-sm">
          <input type="checkbox" bind:checked={isDefault} />
          Use by default for {schema.label} uploads
        </label>

        <datalist id="sample-headers">
          {#each sampleHeaders as h}<option value={h}></option>{/each}
        </datalist>

        <div class="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead class="w-1/3">Field</TableHead>
                <TableHead>CSV column</TableHead>
                <TableHead>Default value</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each schema.fields as f (f.key)}
                <TableRow>
                  <TableCell>
                    <div class="font-medium">
                      {f.label}
                      {#if f.required}<Badge variant="secondary" class="ml-1">Required</Badge>{/if}
                    </div>
                    <div class="font-mono text-xs text-muted-foreground">{f.key}</div>
                    {#if f.description}<div class="text-xs text-muted-foreground mt-1">{f.description}</div>{/if}
                  </TableCell>
                  <TableCell>
                    <Input
                      list="sample-headers"
                      value={columns[f.key] ?? ''}
                      oninput={(e) => (columns = { ...columns, [f.key]: e.currentTarget.value })}
                      placeholder={f.key}
                      aria-label="CSV column for {f.label}"
                    />
                  </TableCell>
                  <TableCell>
                    <Input
                      value={defaults[f.key] ?? ''}
                      oninput={(e) => (defaults = { ...defaults, [f.key]: e.currentTarget.value })}
                      placeholder="—"
                      aria-label="Default value for {f.label}"
                    />
                  </TableCell>
                </TableRow>
              {/each}
            </TableBody>
          </Table>
        </div>

        {#if unmappedHeaders.length > 0}
          <p class="text-xs text-muted-foreground">
            Unused columns in sample: {unmappedHeaders.join(', ')}
          </p>
        {/if}

        <div class="flex gap-2">
          <Button onclick={save}>{editingId ? 'Update Mapping' : 'Save Mapping'}</Button>
          <Button variant="outline" onclick={cancelForm}>Cancel</Button>
        </div>
      </CardContent>
    </Card>
  {/if}

  <Card>
    <CardHeader>
      <CardTitle>Saved Mappings</CardTitle>
      <CardDescription>
        Uploads use the default mapping for each file type. With no mapping, the engine auto-detects the built-in export formats.
      </CardDescription>
    </CardHeader>
    <CardContent>
      {#if loading}
        <Skeleton class="h-32" />
      {:else}
        <div class="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>File type</TableHead>
                <TableHead class="text-right">Mapped fields</TableHead>
                <TableHead class="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each mappings as m (m.id)}
                <TableRow>
                  <TableCell class="font-medium">
                    {m.name}
                    {#if m.is_default}<Badge variant="secondary" class="ml-2">Default</Badge>{/if}
                  </TableCell>
                  <TableCell><Badge variant="outline">{sourceLabel(m.source)}</Badge></TableCell>
                  <TableCell class="text-right tabular-nums">{mappedCount(m)}</TableCell>
                  <TableCell class="text-right">
                    {#if confirmDeleteId === m.id}
                      <span class="text-sm text-muted-foreground mr-2">Delete?</span>
                      <Button variant="destructive" size="sm" onclick={() => remove(m.id)}>Delete</Button>
                      <Button variant="ghost" size="sm" onclick={() => (confirmDeleteId = null)}>Keep</Button>
                    {:else}
                      <Button variant="ghost" size="sm" onclick={() => startEdit(m)}>Edit</Button>
                      <Button variant="ghost" size="sm" onclick={() => (confirmDeleteId = m.id)}>Delete</Button>
                    {/if}
                  </TableCell>
                </TableRow>
              {:else}
                <TableRow><TableCell colspan={4} class="text-muted-foreground">No mappings yet — uploads auto-detect the built-in formats.</TableCell></TableRow>
              {/each}
            </TableBody>
          </Table>
        </div>
      {/if}
    </CardContent>
  </Card>
</div>
