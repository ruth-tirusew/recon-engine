<script lang="ts">
  import { page } from '$app/state';
  import {
    api,
    downloadExport,
    readJsonResponse,
    type Batch,
    type ReconFlag,
    type BatchSummary,
    type ReconExport,
    type DryRunReview,
    type BatchApproveResult,
    type BatchExecuteResult,
    type ActionExecuteResult,
    type ConnectionProfile,
    type FlagPage
  } from '$lib/api';
  import StatCards from '$lib/components/dashboard/stat-cards.svelte';
  import IssueBreakdown from '$lib/components/dashboard/issue-breakdown.svelte';
  import FlagRegister from '$lib/components/dashboard/flag-register.svelte';
  import ValidationErrorsPanel from '$lib/components/upload/validation-errors-panel.svelte';
  import ExecutionResultsPanel from '$lib/components/batches/execution-results-panel.svelte';
  import { parseValidationErrors, type ValidationError } from '$lib/validation-errors';
  import { Badge } from '$lib/components/ui/badge';
  import { Button } from '$lib/components/ui/button';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Label } from '$lib/components/ui/label';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';
  import { issueLabels, getLoanIdFromEvidence, unassociatedFromSummary, isValidUUID, formatTrnCodeSummary, formatActionError, primaryRemediationAction } from '$lib/utils';
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import Download from '@lucide/svelte/icons/download';
  import Play from '@lucide/svelte/icons/play';

  const batchId = $derived(page.params.id ?? '');

  let loadToken = 0;
  let batch = $state<Batch | null>(null);
  let summary = $state<BatchSummary | null>(null);
  let flags = $state<ReconFlag[]>([]);
  let flagsTotal = $state(0);
  let flagsLoading = $state(false);
  let flagsPage = $state(1);
  let flagsPageSize = $state(100);
  let exports = $state<ReconExport[]>([]);
  let dryRunReview = $state<DryRunReview | null>(null);
  let profiles = $state<ConnectionProfile[]>([]);
  let issueFilter = $state('');
  let flagSortField = $state<'issue_code' | 'status' | 'severity' | 'amount' | 'loan_id'>('amount');
  let flagSortDir = $state<'asc' | 'desc'>('desc');
  let loading = $state(true);
  let error = $state('');
  let message = $state('');
  let dryRunLoading = $state(false);
  let exportLoading = $state(false);
  let overviewLoading = $state(false);
  let mqExportLoading = $state(false);
  let executeResults = $state<ActionExecuteResult[]>([]);
  let failFast = $state(false);
  let approver = $state('operator');
  let selectedFlagIds = $state<Set<string>>(new Set());
  let approveLoading = $state(false);
  let executeLoading = $state(false);
  let actionablePage = $state(1);
  let actionablePageSize = $state(50);

  const visibleActionableItems = $derived.by(() => {
    if (!dryRunReview) return [];
    const start = (actionablePage - 1) * actionablePageSize;
    return dryRunReview.items.slice(start, start + actionablePageSize);
  });

  function isPendingAction(status?: string) {
    return status === 'dry_run' || status === 'proposed' || status === 'failed' || status === 'unknown';
  }

  const actionableByIssue = $derived.by(() => {
    if (!dryRunReview) return [];
    const groups = new Map<string, { code: string; pending: number; approved: number }>();
    for (const item of dryRunReview.items) {
      const action = primaryRemediationAction(item.actions);
      const entry = groups.get(item.flag.issue_code) ?? { code: item.flag.issue_code, pending: 0, approved: 0 };
      if (action?.status === 'approved') entry.approved++;
      else if (isPendingAction(action?.status)) entry.pending++;
      groups.set(item.flag.issue_code, entry);
    }
    return [...groups.values()].sort((a, b) => b.pending - a.pending);
  });

  const approvedActionCount = $derived(
    dryRunReview?.items.filter((item) => primaryRemediationAction(item.actions)?.status === 'approved').length ?? 0
  );

  const selectedPendingCount = $derived(
    dryRunReview
      ? dryRunReview.items.filter(
          (item) => selectedFlagIds.has(item.flag.id) && isPendingAction(primaryRemediationAction(item.actions)?.status)
        ).length
      : 0
  );

  async function loadFlags(offset = 0) {
    const id = batchId;
    if (!isValidUUID(id)) return;
    flagsLoading = true;
    const filter = issueFilter;
    try {
      const params = new URLSearchParams({
        limit: String(flagsPageSize),
        offset: String(offset),
        sort: flagSortField,
        sort_dir: flagSortDir
      });
      if (filter) params.set('issue_code', filter);
      const pageData = await api<FlagPage>(`/api/v1/batches/${id}/flags?${params}`);
      flags = pageData.flags;
      flagsTotal = pageData.total;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load flags';
    } finally {
      flagsLoading = false;
    }
  }

  async function loadDryRun(id: string) {
    try {
      dryRunReview = await api<DryRunReview>(`/api/v1/batches/${id}/dry-run`);
      actionablePage = 1;
    } catch {
      dryRunReview = null;
    }
  }

  async function load(id: string) {
    if (!isValidUUID(id)) {
      error = 'Invalid batch id';
      loading = false;
      return;
    }
    const token = ++loadToken;
    loading = true;
    error = '';
    batch = null;
    summary = null;
    flags = [];
    dryRunReview = null;
    try {
      const [nextBatch, nextSummary, nextExports, nextProfiles] = await Promise.all([
        api<Batch>(`/api/v1/batches/${id}`),
        api<BatchSummary>(`/api/v1/batches/${id}/summary`),
        api<ReconExport[]>(`/api/v1/batches/${id}/exports`).then((r) => r ?? []),
        api<ConnectionProfile[]>('/api/v1/profiles').catch(() => [])
      ]);
      if (token !== loadToken) return;
      batch = nextBatch;
      summary = nextSummary;
      exports = nextExports;
      profiles = nextProfiles;
      void loadDryRun(id);
    } catch (e) {
      if (token !== loadToken) return;
      error = e instanceof Error ? e.message : 'Load failed';
    } finally {
      if (token === loadToken) loading = false;
    }
  }

  $effect(() => {
    const id = batchId;
    if (!isValidUUID(id)) return;
    void load(id);
  });

  $effect(() => {
    if (loading || !summary || !isValidUUID(batchId)) return;
    issueFilter;
    flagSortField;
    flagSortDir;
    flagsPage = 1;
  });

  $effect(() => {
    if (loading || !summary || !isValidUUID(batchId)) return;
    const offset = (flagsPage - 1) * flagsPageSize;
    issueFilter;
    flagSortField;
    flagSortDir;
    flagsPage;
    flagsPageSize;
    void loadFlags(offset);
  });

  const issueItems = $derived(
    summary
      ? Object.entries(summary.by_issue_type).map(([code, c]) => ({ code, count: c.open, value: c.value })).sort((a, b) => b.count - a.count)
      : []
  );

  const issueTypeCounts = $derived(
    summary
      ? Object.entries(summary.by_issue_type)
          .map(([code, c]) => ({ code, count: c.total }))
          .sort((a, b) => b.count - a.count)
      : []
  );

  const unassociated = $derived(summary ? unassociatedFromSummary(summary) : { count: 0, value: 0 });

  const batchProfile = $derived(
    batch?.connection_profile_id
      ? profiles.find((p) => p.id === batch.connection_profile_id)
      : null
  );

  const batchValidationErrors = $derived(
    batch?.status === 'failed' ? parseValidationErrors(batch.error_report) : []
  );

  const enrichedExecuteResults = $derived.by(() => {
    return executeResults.map((row) => {
      if (row.payload_json && row.loan_id) return row;
      const item = dryRunReview?.items.find((entry) => entry.flag.id === row.flag_id);
      const action = item?.actions.find((entry) => entry.id === row.action_id) ?? primaryRemediationAction(item?.actions ?? []);
      return {
        ...row,
        loan_id: row.loan_id || getLoanIdFromEvidence(item?.flag.evidence_json),
        action_type: row.action_type || action?.action_type,
        payload_json: row.payload_json || action?.payload_json
      };
    });
  });

  async function runDryRun() {
    const id = batchId;
    if (!isValidUUID(id)) return;
    dryRunLoading = true;
    error = '';
    try {
      dryRunReview = await api<DryRunReview>(`/api/v1/batches/${id}/dry-run`, { method: 'POST' });
      selectedFlagIds = new Set();
      message = `Prepared ${dryRunReview.total} actionable items — approve by issue type or loan, then run automation`;
    } catch (e) {
      error = e instanceof Error ? e.message : 'Dry run failed';
    } finally {
      dryRunLoading = false;
    }
  }

  async function approveByIssue(issueCode: string) {
    const id = batchId;
    if (!isValidUUID(id)) return;
    approveLoading = true;
    error = '';
    try {
      const result = await api<BatchApproveResult>(`/api/v1/batches/${id}/dry-run/approve`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approved_by: approver, issue_codes: [issueCode] })
      });
      message = `Approved ${result.approved} actions for ${issueLabels[issueCode] ?? issueCode}`;
      await loadDryRun(id);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Approval failed';
    } finally {
      approveLoading = false;
    }
  }

  function toggleFlagSelection(flagId: string) {
    const next = new Set(selectedFlagIds);
    if (next.has(flagId)) next.delete(flagId);
    else next.add(flagId);
    selectedFlagIds = next;
  }

  async function approveSelected() {
    const id = batchId;
    if (!isValidUUID(id) || selectedPendingCount === 0) return;
    approveLoading = true;
    error = '';
    try {
      const flag_ids = dryRunReview!.items
        .filter((item) => selectedFlagIds.has(item.flag.id) && isPendingAction(primaryRemediationAction(item.actions)?.status))
        .map((item) => item.flag.id);
      const result = await api<BatchApproveResult>(`/api/v1/batches/${id}/dry-run/approve`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ approved_by: approver, flag_ids })
      });
      message = `Approved ${result.approved} selected actions`;
      selectedFlagIds = new Set();
      await loadDryRun(id);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Approval failed';
    } finally {
      approveLoading = false;
    }
  }

  async function executeDryRun() {
    const id = batchId;
    if (!isValidUUID(id)) return;
    if (approvedActionCount === 0) {
      error = 'Approve actions by issue type or selected loans before running automation';
      return;
    }
    error = '';
    executeResults = [];
    executeLoading = true;
    try {
      const body: Record<string, unknown> = { approved_by: approver, fail_fast: failFast };
      const scopeIds = dryRunReview!.items
        .filter((item) => selectedFlagIds.size > 0 && selectedFlagIds.has(item.flag.id) && primaryRemediationAction(item.actions)?.status === 'approved')
        .map((item) => item.flag.id);
      if (selectedFlagIds.size > 0 && scopeIds.length > 0) {
        body.flag_ids = scopeIds;
      }
      const result = await api<BatchExecuteResult>(
        `/api/v1/batches/${id}/dry-run/execute`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        }
      );
      executeResults = result.results ?? [];
      message = `Automation complete — ${result.executed} executed, ${result.failed} failed, ${result.skipped} skipped, ${result.unknown} unknown`;
      await load(id);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Automation failed';
    } finally {
      executeLoading = false;
    }
  }

  async function generateExport(excludeUnassociated = false) {
    const id = batchId;
    if (!isValidUUID(id)) return;
    error = '';
    message = '';
    exportLoading = true;
    try {
      const query = excludeUnassociated ? '?exclude_unassociated=true' : '';
      const exp = await api<ReconExport>(`/api/v1/batches/${id}/export${query}`, { method: 'POST' });
      exports = [exp, ...(exports ?? [])];
      message = excludeUnassociated
        ? 'Export generated (unassociated GL accounts excluded)'
        : 'Export generated';
      await downloadExport(exp.id, exp.file_ref.split('/').pop());
    } catch (e) {
      error = e instanceof Error ? e.message : 'Export failed';
    } finally {
      exportLoading = false;
    }
  }

  async function generateOverviewExport() {
    const id = batchId;
    if (!isValidUUID(id)) return;
    error = '';
    message = '';
    overviewLoading = true;
    try {
      const exp = await api<ReconExport>(`/api/v1/batches/${id}/export-overview`, { method: 'POST' });
      exports = [exp, ...(exports ?? [])];
      message = 'Per-account overview export generated';
      await downloadExport(exp.id, exp.file_ref.split('/').pop());
    } catch (e) {
      error = e instanceof Error ? e.message : 'Overview export failed';
    } finally {
      overviewLoading = false;
    }
  }

  async function generateMQExport() {
    const id = batchId;
    if (!isValidUUID(id)) return;
    error = '';
    message = '';
    mqExportLoading = true;
    try {
      const result = await api<{ export?: ReconExport; count: number; directory?: string }>(
        `/api/v1/batches/${id}/export-mq`,
        { method: 'POST' }
      );
      if (!result.export?.id) {
        throw new Error(
          result.directory
            ? 'MQ export was generated on the server but client download is unavailable — restart the backend, then try again'
            : 'MQ export did not return a downloadable file'
        );
      }
      exports = [result.export, ...(exports ?? [])];
      const filename = result.export.file_ref.split('/').pop() ?? `batch_${id}_mq.zip`;
      await downloadExport(result.export.id, filename);
      message = `MQ JSON export downloaded (${result.count} messages)`;
    } catch (e) {
      error = e instanceof Error ? e.message : 'MQ export failed';
    } finally {
      mqExportLoading = false;
    }
  }

  async function handleDownload(exp: ReconExport) {
    error = '';
    try {
      await downloadExport(exp.id, exp.file_ref.split('/').pop());
    } catch (e) {
      error = e instanceof Error ? e.message : 'Download failed';
    }
  }

  async function finalize() {
    const id = batchId;
    if (!isValidUUID(id)) return;
    try {
      const exp = await api<ReconExport>(`/api/v1/batches/${id}/finalize`, { method: 'POST' });
      exports = [exp, ...(exports ?? [])];
      message = 'Batch finalized and export generated';
      await load(id);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Finalize failed';
    }
  }
</script>

<div class="space-y-6">
  <div class="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
    <div class="flex items-start gap-3 min-w-0">
      <Button variant="ghost" size="icon" href="/batches" class="shrink-0 mt-1"><ArrowLeft class="size-4" /></Button>
      <div class="min-w-0">
        <h1 class="text-2xl font-bold tracking-tight sm:text-3xl">Batch Analysis</h1>
        {#if batch}
          <p class="text-muted-foreground mt-1 font-mono text-xs sm:text-sm truncate">{batch.id}</p>
          {#if batchProfile}
            <p class="text-muted-foreground mt-1 text-xs">Profile: {batchProfile.name}</p>
          {:else if batch.connection_profile_id}
            <p class="text-muted-foreground mt-1 text-xs">Profile: {batch.connection_profile_id}</p>
          {:else}
            <p class="text-muted-foreground mt-1 text-xs">No connection profile attached</p>
          {/if}
        {/if}
      </div>
    </div>
    <div class="flex shrink-0 flex-wrap items-center gap-2 sm:ml-auto">
      {#if batch}<Badge variant="secondary">{batch.status.replaceAll('_', ' ')}</Badge>{/if}
      <Button variant="outline" onclick={runDryRun} disabled={dryRunLoading}>
        <Play class="size-4" />
        {dryRunLoading ? 'Preparing…' : 'Prepare Actions'}
      </Button>
      <Button variant="outline" onclick={() => generateExport(false)} disabled={exportLoading}>
        <Download class="size-4" />
        {exportLoading ? 'Exporting…' : 'Export All'}
      </Button>
      <Button variant="outline" onclick={() => generateExport(true)} disabled={exportLoading}>
        <Download class="size-4" />
        Export (Loan-associated)
      </Button>
      <Button variant="outline" onclick={generateOverviewExport} disabled={overviewLoading}>
        <Download class="size-4" />
        {overviewLoading ? 'Exporting…' : 'Export Overview'}
      </Button>
      {#if batch?.ledger_file_ref}
        <Button variant="outline" onclick={generateMQExport} disabled={mqExportLoading}>
          <Download class="size-4" />
          {mqExportLoading ? 'Exporting MQ…' : 'Download MQ JSON'}
        </Button>
      {/if}
      <Button onclick={finalize} disabled={batch?.status === 'finalized'}>
        {batch?.status === 'finalized' ? 'Finalized' : 'Finalize'}
      </Button>
    </div>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  {#if !loading && batchValidationErrors.length > 0}
    <ValidationErrorsPanel errors={batchValidationErrors} batchId={batch?.id} />
  {/if}

  {#if loading}
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
      {#each Array(5) as _}
        <Skeleton class="h-32" />
      {/each}
    </div>
    <Skeleton class="h-64" />
    <Skeleton class="h-96" />
  {:else if summary}
    <StatCards
      totalFlags={summary.total_flags}
      openCount={summary.open_count}
      resolvedCount={summary.resolved_count}
      netVariance={summary.net_variance}
      unassociatedCount={unassociated.count}
      unassociatedValue={unassociated.value}
      totalOverpaidAmount={summary.total_overpaid_amount}
      missingInFineract={summary.variance_breakdown?.missing_in_fineract ?? 0}
      missingInGL={summary.variance_breakdown?.missing_in_gl ?? 0}
      overpayment={summary.variance_breakdown?.overpayment ?? 0}
      informationalCount={summary.informational_count ?? 0}
      informationalValue={summary.informational_value ?? 0}
      glExcludedRowCount={summary.informational?.gl_excluded_row_count ?? 0}
      glExcludedSummary={formatTrnCodeSummary(summary.informational?.gl_excluded_by_trn_code)}
      batchCount={1}
    />

    {#if dryRunReview && dryRunReview.total > 0}
      <Card>
        <CardHeader>
          <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div>
              <CardTitle>Actionable Items</CardTitle>
              <CardDescription>
                Approve by issue type (e.g. Missing in Fineract) or select individual loans, then run automation on approved actions only.
                {approvedActionCount} approved · {dryRunReview.total} total with actions.
              </CardDescription>
            </div>
            <div class="flex flex-wrap items-end gap-2">
              <div class="space-y-1">
                <Label class="text-xs">Approver</Label>
                <input
                  class="flex h-9 w-36 rounded-sm border border-input bg-background px-3 text-sm"
                  bind:value={approver}
                />
              </div>
              <label class="flex items-center gap-2 text-sm text-muted-foreground pb-2">
                <input type="checkbox" bind:checked={failFast} />
                Fail fast
              </label>
              <Button variant="outline" onclick={approveSelected} disabled={approveLoading || selectedPendingCount === 0}>
                Approve selected ({selectedPendingCount})
              </Button>
              <Button
                variant="destructive"
                onclick={executeDryRun}
                disabled={executeLoading || approvedActionCount === 0}
              >
                {executeLoading ? 'Running…' : `Run automation (${approvedActionCount})`}
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent class="space-y-4">
          {#if actionableByIssue.length > 0}
            <div class="flex flex-wrap gap-2">
              {#each actionableByIssue as group}
                {#if group.pending > 0}
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={approveLoading}
                    onclick={() => approveByIssue(group.code)}
                  >
                    Approve {issueLabels[group.code] ?? group.code} ({group.pending})
                  </Button>
                {/if}
              {/each}
            </div>
          {/if}
          <div class="rounded-md border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead class="w-10"></TableHead>
                  <TableHead>Issue</TableHead>
                  <TableHead>Loan ID</TableHead>
                  <TableHead>Action</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>Failure reason</TableHead>
                  <TableHead class="text-right">Amount</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {#each visibleActionableItems as item}
                  {@const action = primaryRemediationAction(item.actions)}
                  {@const loanId = getLoanIdFromEvidence(item.flag.evidence_json)}
                  {@const canSelect = isPendingAction(action?.status)}
                  {@const failureReason = action ? formatActionError(action.fineract_response) : ''}
                  <TableRow>
                    <TableCell>
                      {#if canSelect}
                        <input
                          type="checkbox"
                          checked={selectedFlagIds.has(item.flag.id)}
                          onchange={() => toggleFlagSelection(item.flag.id)}
                          aria-label="Select loan {loanId || item.flag.id}"
                        />
                      {/if}
                    </TableCell>
                    <TableCell>{issueLabels[item.flag.issue_code] ?? item.flag.issue_code}</TableCell>
                    <TableCell class="font-mono text-xs">{loanId || '—'}</TableCell>
                    <TableCell>{action?.action_type ?? '—'}</TableCell>
                    <TableCell>
                      <Badge variant={action?.status === 'approved' ? 'default' : action?.status === 'failed' || action?.status === 'unknown' ? 'destructive' : 'secondary'}>
                        {action?.status ?? 'none'}
                      </Badge>
                      {#if item.actions.length > 1}
                        <span class="ml-1 text-xs text-muted-foreground">({item.actions.length} actions)</span>
                      {/if}
                    </TableCell>
                    <TableCell class="max-w-xs text-xs text-destructive">{failureReason || '—'}</TableCell>
                    <TableCell class="text-right tabular-nums">{item.flag.amount?.toLocaleString() ?? '—'}</TableCell>
                  </TableRow>
                {/each}
              </TableBody>
            </Table>
          </div>
          <DataTablePagination
            bind:page={actionablePage}
            bind:pageSize={actionablePageSize}
            totalItems={dryRunReview.items.length}
          />
        </CardContent>
      </Card>
    {/if}

    {#if executeResults.length > 0}
      <Card>
        <CardHeader>
          <CardTitle>Execution Results</CardTitle>
          <CardDescription>Click a row to expand loan details and the Fineract curl command</CardDescription>
        </CardHeader>
        <CardContent class="space-y-0">
          <ExecutionResultsPanel results={enrichedExecuteResults} profile={batchProfile} />
        </CardContent>
      </Card>
    {/if}

    {#if exports.length > 0}
      <Card>
        <CardHeader>
          <CardTitle>Exports</CardTitle>
          <CardDescription>Download generated CSV reports for this batch</CardDescription>
        </CardHeader>
        <CardContent class="space-y-2">
          {#each exports as exp}
            <div class="flex items-center justify-between gap-3 rounded-sm border px-4 py-3">
              <div>
                <div class="text-sm font-medium">{exp.file_ref.split('/').pop()}</div>
                <div class="text-xs text-muted-foreground">{new Date(exp.generated_at).toLocaleString()}</div>
              </div>
              <Button variant="outline" size="sm" onclick={() => handleDownload(exp)}>
                <Download class="size-4" />
                Download
              </Button>
            </div>
          {/each}
        </CardContent>
      </Card>
    {/if}

    <IssueBreakdown
      items={issueItems}
      title="Batch Issue Mix"
      description="Open flags in this batch by type — click to filter register"
      bind:activeCode={issueFilter}
    />

    <FlagRegister
      {flags}
      bind:issueFilter
      bind:sortField={flagSortField}
      bind:sortDir={flagSortDir}
      bind:page={flagsPage}
      bind:pageSize={flagsPageSize}
      totalCount={flagsTotal}
      issueTypeCounts={issueTypeCounts}
      loading={flagsLoading}
    />
  {/if}
</div>
