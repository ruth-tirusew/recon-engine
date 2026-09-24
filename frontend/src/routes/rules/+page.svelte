<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type AutomationRule, type ReconFlag, type RuleCondition, type RuleSchema } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Input } from '$lib/components/ui/input';
  import { Label } from '$lib/components/ui/label';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';

  type Preview = {
    rule_id: string;
    rule_name: string;
    enabled: boolean;
    count: number;
    requires_approval: boolean;
    matched_flags: ReconFlag[];
  };

  const operatorLabels: Record<string, string> = { lt: '<', lte: '≤', gt: '>', gte: '≥', eq: '=' };
  const previewLimit = 50;

  let rules = $state<AutomationRule[]>([]);
  let schema = $state<RuleSchema>({ operators: [], issues: [] });
  let preview = $state<Preview | null>(null);
  let error = $state('');
  let message = $state('');
  let page = $state(1);
  let pageSize = $state(25);

  let showForm = $state(false);
  let editingId = $state<string | null>(null);
  let name = $state('');
  let issueType = $state('');
  let actionType = $state('');
  let requiresApproval = $state(true);
  let enabled = $state(false);
  let conditions = $state<RuleCondition[]>([]);
  let confirmDeleteId = $state<string | null>(null);

  const visibleRules = $derived(paginateSlice(rules, page, pageSize));
  const issueSpec = $derived(schema.issues.find((i) => i.issue_type === issueType));

  async function load() {
    error = '';
    try {
      [rules, schema] = await Promise.all([
        api<AutomationRule[] | null>('/api/v1/rules').then((r) => r ?? []),
        api<RuleSchema>('/api/v1/rules/schema')
      ]);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Load failed';
    }
  }

  onMount(load);

  function onIssueChange() {
    const spec = schema.issues.find((i) => i.issue_type === issueType);
    if (spec && !spec.action_types.includes(actionType)) actionType = spec.action_types[0] ?? '';
    if (spec?.always_requires_approval) requiresApproval = true;
  }

  function startCreate() {
    editingId = null;
    name = '';
    issueType = schema.issues[0]?.issue_type ?? '';
    actionType = '';
    requiresApproval = true;
    enabled = false;
    conditions = [];
    onIssueChange();
    showForm = true;
    message = '';
    error = '';
  }

  function startEdit(r: AutomationRule) {
    editingId = r.id;
    name = r.name;
    issueType = r.issue_type;
    actionType = r.action_type;
    requiresApproval = r.requires_approval;
    enabled = r.enabled;
    conditions = (r.conditions ?? []).map((c) => ({ ...c }));
    showForm = true;
    message = '';
    error = '';
  }

  function cancelForm() {
    showForm = false;
    editingId = null;
  }

  function addCondition() {
    conditions = [...conditions, { field: issueSpec?.suggested_fields[0] ?? 'amount', operator: 'lte', value: 0 }];
  }

  function removeCondition(index: number) {
    conditions = conditions.filter((_, i) => i !== index);
  }

  async function putRule(id: string | null, body: Omit<AutomationRule, 'id' | 'created_at'>) {
    return api<AutomationRule>(id ? `/api/v1/rules/${id}` : '/api/v1/rules', {
      method: id ? 'PUT' : 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body)
    });
  }

  async function save() {
    error = '';
    message = '';
    if (!name.trim()) {
      error = 'Name is required';
      return;
    }
    try {
      await putRule(editingId, {
        name: name.trim(),
        issue_type: issueType,
        action_type: actionType,
        requires_approval: requiresApproval,
        enabled,
        conditions: conditions.map((c) => ({ field: c.field.trim(), operator: c.operator, value: Number(c.value) }))
      });
      message = editingId ? 'Rule updated' : 'Rule created';
      showForm = false;
      editingId = null;
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to save rule';
    }
  }

  async function toggleEnabled(r: AutomationRule) {
    error = '';
    message = '';
    try {
      const { id, created_at, ...body } = r;
      await putRule(id, { ...body, enabled: !r.enabled });
      message = `${r.name} ${r.enabled ? 'disabled' : 'enabled'}`;
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to update rule';
    }
  }

  async function remove(id: string) {
    error = '';
    message = '';
    try {
      const res = await fetch(`/api/v1/rules/${id}`, { method: 'DELETE' });
      if (!res.ok && res.status !== 404) throw new Error(`Delete failed (${res.status})`);
      if (preview?.rule_id === id) preview = null;
      confirmDeleteId = null;
      message = 'Rule deleted';
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to delete rule';
    }
  }

  async function previewRule(id: string) {
    error = '';
    try {
      preview = await api<Preview>(`/api/v1/rules/${id}/preview`);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Preview failed';
    }
  }

  function describeConditions(r: AutomationRule) {
    const list = r.conditions ?? [];
    if (list.length === 0) return 'All open flags';
    return list.map((c) => `${c.field} ${operatorLabels[c.operator] ?? c.operator} ${c.value}`).join(' and ');
  }
</script>

<div class="space-y-6">
  <div class="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
    <div>
      <h1 class="text-3xl font-bold tracking-tight">Automation Rules</h1>
      <p class="text-muted-foreground mt-1">New rules start disabled. Reversals and loan corrections always require approval.</p>
    </div>
    <Button onclick={() => (showForm ? cancelForm() : startCreate())}>{showForm ? 'Cancel' : 'New Rule'}</Button>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  {#if showForm}
    <Card>
      <CardHeader>
        <CardTitle>{editingId ? 'Edit Rule' : 'Create Rule'}</CardTitle>
        <CardDescription>A rule matches open flags of one issue type where every condition holds.</CardDescription>
      </CardHeader>
      <CardContent class="space-y-6">
        <div class="grid gap-4 sm:grid-cols-3">
          <div class="space-y-2"><Label for="r-name">Name</Label><Input id="r-name" bind:value={name} placeholder="Small day drifts" /></div>
          <div class="space-y-2">
            <Label for="r-issue">Issue type</Label>
            <select id="r-issue" bind:value={issueType} onchange={onIssueChange} class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm">
              {#each schema.issues as i}<option value={i.issue_type}>{i.issue_type}</option>{/each}
            </select>
          </div>
          <div class="space-y-2">
            <Label for="r-action">Action</Label>
            <select id="r-action" bind:value={actionType} class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm">
              {#each issueSpec?.action_types ?? [] as a}<option value={a}>{a}</option>{/each}
            </select>
          </div>
        </div>

        <div class="flex flex-wrap gap-6 text-sm">
          <label class="flex items-center gap-2">
            <input type="checkbox" bind:checked={requiresApproval} disabled={issueSpec?.always_requires_approval} />
            Requires approval
            {#if issueSpec?.always_requires_approval}<span class="text-xs text-muted-foreground">(always required for this issue)</span>{/if}
          </label>
          <label class="flex items-center gap-2">
            <input type="checkbox" bind:checked={enabled} />
            Enabled
          </label>
        </div>

        <div class="space-y-3 rounded-md border p-4">
          <div class="flex items-center justify-between">
            <div>
              <p class="text-sm font-medium">Conditions</p>
              <p class="text-xs text-muted-foreground">
                <span class="font-mono">amount</span> is the flag amount; other fields are read from the flag's evidence.
                A flag without the field never matches.
              </p>
            </div>
            <Button type="button" variant="outline" size="sm" onclick={addCondition}>Add condition</Button>
          </div>
          <datalist id="rule-fields">
            {#each issueSpec?.suggested_fields ?? [] as f}<option value={f}></option>{/each}
          </datalist>
          {#each conditions as c, index}
            <div class="grid gap-2 sm:grid-cols-[2fr_1fr_1fr_auto] items-end">
              <div class="space-y-1">
                <Label class="text-xs">Field</Label>
                <Input list="rule-fields" bind:value={c.field} />
              </div>
              <div class="space-y-1">
                <Label class="text-xs">Operator</Label>
                <select bind:value={c.operator} class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm">
                  {#each schema.operators as op}<option value={op}>{operatorLabels[op] ?? op}</option>{/each}
                </select>
              </div>
              <div class="space-y-1">
                <Label class="text-xs">Value</Label>
                <Input type="number" step="any" bind:value={c.value} />
              </div>
              <Button type="button" variant="ghost" size="sm" onclick={() => removeCondition(index)}>Remove</Button>
            </div>
          {:else}
            <p class="text-xs text-muted-foreground">No conditions — the rule matches every open flag of this issue type.</p>
          {/each}
        </div>

        <div class="flex gap-2">
          <Button onclick={save}>{editingId ? 'Update Rule' : 'Save Rule'}</Button>
          <Button variant="outline" onclick={cancelForm}>Cancel</Button>
        </div>
      </CardContent>
    </Card>
  {/if}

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
              <TableHead>Conditions</TableHead>
              <TableHead>Action</TableHead>
              <TableHead>Approval</TableHead>
              <TableHead>Enabled</TableHead>
              <TableHead class="text-right">Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {#each visibleRules as r (r.id)}
              <TableRow>
                <TableCell class="font-medium">{r.name}</TableCell>
                <TableCell>{r.issue_type}</TableCell>
                <TableCell class="font-mono text-xs">{describeConditions(r)}</TableCell>
                <TableCell class="font-mono text-xs">{r.action_type}</TableCell>
                <TableCell><Badge variant={r.requires_approval ? 'destructive' : 'secondary'}>{r.requires_approval ? 'Required' : 'Optional'}</Badge></TableCell>
                <TableCell>
                  <button type="button" onclick={() => toggleEnabled(r)} aria-label="{r.enabled ? 'Disable' : 'Enable'} {r.name}">
                    <Badge variant={r.enabled ? 'default' : 'outline'}>{r.enabled ? 'On' : 'Off'}</Badge>
                  </button>
                </TableCell>
                <TableCell class="text-right whitespace-nowrap">
                  {#if confirmDeleteId === r.id}
                    <span class="text-sm text-muted-foreground mr-2">Delete?</span>
                    <Button variant="destructive" size="sm" onclick={() => remove(r.id)}>Delete</Button>
                    <Button variant="ghost" size="sm" onclick={() => (confirmDeleteId = null)}>Keep</Button>
                  {:else}
                    <Button variant="outline" size="sm" onclick={() => previewRule(r.id)}>Preview</Button>
                    <Button variant="ghost" size="sm" onclick={() => startEdit(r)}>Edit</Button>
                    <Button variant="ghost" size="sm" onclick={() => (confirmDeleteId = r.id)}>Delete</Button>
                  {/if}
                </TableCell>
              </TableRow>
            {:else}
              <TableRow><TableCell colspan={7} class="text-muted-foreground">No rules configured.</TableCell></TableRow>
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
        <CardTitle>Bulk Preview · {preview.rule_name}</CardTitle>
        <CardDescription>
          {preview.count} open flags matched · Approval required: {preview.requires_approval ? 'Yes' : 'No'}
          {#if !preview.enabled} · Rule is disabled{/if}
        </CardDescription>
      </CardHeader>
      {#if preview.count > 0}
        <CardContent>
          <div class="rounded-md border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Flag</TableHead>
                  <TableHead>GL ref</TableHead>
                  <TableHead>Fineract ref</TableHead>
                  <TableHead class="text-right">Amount</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {#each preview.matched_flags.slice(0, previewLimit) as f (f.id)}
                  <TableRow>
                    <TableCell><a href="/flags/{f.id}" class="font-mono text-xs underline">{f.id.slice(0, 8)}</a></TableCell>
                    <TableCell class="font-mono text-xs">{f.gl_reference ?? '—'}</TableCell>
                    <TableCell class="font-mono text-xs">{f.fineract_reference ?? '—'}</TableCell>
                    <TableCell class="text-right tabular-nums">{f.amount?.toLocaleString() ?? '—'}</TableCell>
                  </TableRow>
                {/each}
              </TableBody>
            </Table>
          </div>
          {#if preview.count > previewLimit}
            <p class="mt-2 text-xs text-muted-foreground">Showing the first {previewLimit} of {preview.count}.</p>
          {/if}
        </CardContent>
      {/if}
    </Card>
  {/if}
</div>
