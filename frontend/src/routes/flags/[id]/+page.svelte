<script lang="ts">
  import { page } from '$app/state';
  import { api, type ReconFlag, type ReconAction } from '$lib/api';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Input } from '$lib/components/ui/input';
  import { Label } from '$lib/components/ui/label';
  import {
    getLoanIdFromEvidence,
    issueLabels,
    statusLabels,
    statusBadgeVariant,
    isValidUUID,
    formatActionError,
    isObsoleteReversalAction,
    sortRemediationActions
  } from '$lib/utils';
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';

  const flagId = $derived(page.params.id ?? '');

  let flag = $state<ReconFlag | null>(null);
  let actions = $state<ReconAction[]>([]);
  let error = $state('');
  let message = $state('');
  let approver = $state('operator');

  async function load() {
    const id = flagId;
    if (!isValidUUID(id)) {
      error = 'Invalid flag id';
      return;
    }
    try {
      const data = await api<{ flag: ReconFlag; actions: ReconAction[] }>(`/api/v1/flags/${id}`);
      flag = data.flag;
      actions = data.actions ?? [];
    } catch (e) {
      error = e instanceof Error ? e.message : 'Load failed';
    }
  }

  $effect(() => {
    if (!isValidUUID(flagId)) return;
    void load();
  });

  async function approve(actionId: string, execute: boolean) {
    try {
      await api(`/api/v1/actions/${actionId}/approve`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approved_by: approver, execute })
      });
      message = execute ? 'Action executed' : 'Action approved (dry-run only)';
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Approval failed';
    }
  }

  async function reject(actionId: string) {
    try {
      await api(`/api/v1/actions/${actionId}/reject`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approved_by: approver })
      });
      message = 'Action rejected';
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Reject failed';
    }
  }

  async function proposeDryRun() {
    try {
      await api(`/api/v1/flags/${flagId}/propose-action`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ dry_run: true })
      });
      message = 'Dry-run action proposed';
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Propose failed';
    }
  }

  const evidenceFields = $derived(() => {
    if (!flag?.evidence_json) return [];
    return Object.entries(flag.evidence_json).filter(([k]) => k !== 'reason' && k !== 'presence');
  });

  const presence = $derived(() => {
    const p = flag?.evidence_json?.presence;
    if (!p || typeof p !== 'object') return null;
    return p as Record<string, boolean>;
  });

  const visibleActions = $derived(sortRemediationActions(actions.filter((a) => !isObsoleteReversalAction(a, actions))));
  const hiddenObsoleteCount = $derived(actions.filter((a) => isObsoleteReversalAction(a, actions)).length);
</script>

<div class="space-y-6">
  <div class="flex items-center gap-3">
    <Button variant="ghost" size="icon" href="javascript:history.back()"><ArrowLeft class="size-4" /></Button>
    <div>
      <h1 class="text-3xl font-bold tracking-tight">Flag Detail</h1>
      <p class="text-muted-foreground mt-1 font-mono text-sm">{flagId}</p>
    </div>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  {#if flag}
    <Card>
      <CardHeader>
        <CardTitle>{issueLabels[flag.issue_code] ?? flag.issue_code}</CardTitle>
        <CardDescription class="flex flex-wrap gap-2 mt-2">
          <Badge variant={statusBadgeVariant(flag.status)}>{statusLabels[flag.status] ?? flag.status}</Badge>
          <Badge variant="outline">{flag.severity}</Badge>
          {#if getLoanIdFromEvidence(flag.evidence_json)}
            <Badge variant="outline">Loan {getLoanIdFromEvidence(flag.evidence_json)}</Badge>
          {/if}
        </CardDescription>
      </CardHeader>
      <CardContent class="space-y-4">
        <div class="grid gap-3 sm:grid-cols-2">
          {#if flag.gl_reference}<div><span class="text-xs text-muted-foreground">GL Reference</span><div class="font-mono text-sm">{flag.gl_reference}</div></div>{/if}
          {#if flag.fineract_reference}<div><span class="text-xs text-muted-foreground">Fineract Reference</span><div class="font-mono text-sm">{flag.fineract_reference}</div></div>{/if}
          {#if flag.amount != null}<div><span class="text-xs text-muted-foreground">Amount</span><div class="font-semibold tabular-nums">{flag.amount.toLocaleString()}</div></div>{/if}
        </div>
        {#if typeof flag.evidence_json?.reason === 'string'}
          <p class="text-sm text-muted-foreground">{flag.evidence_json.reason}</p>
        {/if}
        {#if presence()}
          <div class="flex flex-wrap gap-2">
            <Badge variant={presence()?.ledger ? 'default' : 'outline'}>Ledger {presence()?.ledger ? '✓' : '✗'}</Badge>
            <Badge variant={presence()?.fineract ? 'default' : 'outline'}>Fineract {presence()?.fineract ? '✓' : '✗'}</Badge>
            <Badge variant={presence()?.gl ? 'default' : 'outline'}>GL {presence()?.gl ? '✓' : '✗'}</Badge>
          </div>
        {/if}
        <div class="grid gap-2 sm:grid-cols-2">
          {#each evidenceFields() as [key, value]}
            <div class="rounded-sm border px-3 py-2">
              <div class="text-xs text-muted-foreground">{key.replaceAll('_', ' ')}</div>
              <div class="text-sm font-mono break-all">{value == null ? '—' : String(value)}</div>
            </div>
          {/each}
        </div>
      </CardContent>
    </Card>

    <Card>
      <CardHeader>
        <CardTitle>Remediation Actions</CardTitle>
        <CardDescription>
          Dry-run by default. High-risk reversals require manual approval.
          {#if hiddenObsoleteCount > 0}
            {hiddenObsoleteCount} outdated pre-fix {hiddenObsoleteCount === 1 ? 'action is' : 'actions are'} hidden.
          {/if}
        </CardDescription>
      </CardHeader>
      <CardContent class="space-y-4">
        {#if visibleActions.length}
          {#each visibleActions as a}
            <div class="rounded-lg border p-4 space-y-3">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-medium">{a.action_type}</span>
                <Badge variant={a.status === 'failed' || a.status === 'unknown' ? 'destructive' : 'secondary'}>{a.status}</Badge>
                {#if a.payload_json?.transaction_id}
                  <Badge variant="outline" class="font-mono text-xs">tx {String(a.payload_json.transaction_id)}</Badge>
                {/if}
              </div>
              {#if a.status === 'failed' || a.status === 'unknown'}
                {@const failureReason = formatActionError(a.fineract_response)}
                {#if failureReason}
                  <p class="rounded-sm bg-destructive/10 px-3 py-2 text-sm text-destructive">{failureReason}</p>
                {/if}
              {/if}
              <pre class="overflow-x-auto rounded-sm bg-muted p-3 text-xs">{JSON.stringify(a.payload_json, null, 2)}</pre>
              {#if a.fineract_response && (a.status === 'failed' || a.status === 'unknown' || a.status === 'executed')}
                <div class="space-y-1">
                  <div class="text-xs text-muted-foreground">Fineract response</div>
                  <pre class="overflow-x-auto rounded-sm bg-muted p-3 text-xs">{JSON.stringify(a.fineract_response, null, 2)}</pre>
                </div>
              {/if}
              {#if a.status === 'proposed' || a.status === 'dry_run'}
                <div class="flex flex-wrap items-end gap-3">
                  <div class="space-y-2"><Label>Approver</Label><Input bind:value={approver} class="w-48" /></div>
                  <Button variant="outline" onclick={() => approve(a.id, false)}>Approve (dry)</Button>
                  <Button variant="destructive" onclick={() => approve(a.id, true)}>Approve & Execute</Button>
                  <Button variant="ghost" onclick={() => reject(a.id)}>Reject</Button>
                </div>
              {:else if a.status === 'approved' || a.status === 'failed' || a.status === 'unknown'}
                <div class="flex flex-wrap items-end gap-3">
                  <div class="space-y-2"><Label>Approver</Label><Input bind:value={approver} class="w-48" /></div>
                  <Button variant="destructive" onclick={() => approve(a.id, true)}>Execute</Button>
                  <Button variant="ghost" onclick={() => reject(a.id)}>Reject</Button>
                </div>
              {/if}
            </div>
          {/each}
        {:else if actions.length}
          <p class="text-sm text-muted-foreground">Only outdated failed actions remain. Re-propose to create Fineract 1.8 adjust payloads.</p>
          <Button onclick={proposeDryRun}>Propose Dry-run Action</Button>
        {:else}
          <Button onclick={proposeDryRun}>Propose Dry-run Action</Button>
        {/if}
      </CardContent>
    </Card>
  {/if}
</div>
