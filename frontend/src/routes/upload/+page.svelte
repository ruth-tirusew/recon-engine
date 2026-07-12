<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { api, readJsonResponse, type Batch, type ConnectionProfile } from '$lib/api';
  import { isValidUUID } from '$lib/utils';
  import { getDefaultProfileId, setDefaultProfileId } from '$lib/profile-preference';
  import { Button } from '$lib/components/ui/button';
  import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '$lib/components/ui/card';
  import { Label } from '$lib/components/ui/label';
  import { Input } from '$lib/components/ui/input';
  import UploadIcon from '@lucide/svelte/icons/upload';
  import FileSpreadsheet from '@lucide/svelte/icons/file-spreadsheet';
  import ValidationErrorsPanel from '$lib/components/upload/validation-errors-panel.svelte';
  import { parseValidationErrors, type ValidationError } from '$lib/validation-errors';

  let glFile = $state<FileList | null>(null);
  let finFile = $state<FileList | null>(null);
  let profiles = $state<ConnectionProfile[]>([]);
  let selectedProfileId = $state('');
  let loading = $state(false);
  let message = $state('');
  let error = $state('');
  let validationErrors = $state<ValidationError[]>([]);
  let failedBatchId = $state('');

  onMount(async () => {
    try {
      profiles = (await api<ConnectionProfile[]>('/api/v1/profiles')) ?? [];
      const savedDefault = getDefaultProfileId();
      if (savedDefault && profiles.some((p) => p.id === savedDefault)) {
        selectedProfileId = savedDefault;
      } else if (profiles.length === 1) {
        selectedProfileId = profiles[0].id;
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load connection profiles';
    }
  });

  function onProfileChange() {
    setDefaultProfileId(selectedProfileId);
  }

  async function upload() {
    if (!glFile?.[0] || !finFile?.[0]) {
      error = 'Both GL and Fineract CSV files are required';
      return;
    }
    loading = true;
    error = '';
    message = '';
    validationErrors = [];
    failedBatchId = '';
    try {
      const batchBody = selectedProfileId
        ? { connection_profile_id: selectedProfileId }
        : {};
      const batch = await api<{ id: string }>('/api/v1/batches', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(batchBody)
      });
      if (!isValidUUID(batch.id)) {
        throw new Error('Server returned an invalid batch id');
      }
      const form = new FormData();
      form.append('gl_csv', glFile[0]);
      form.append('fineract_csv', finFile[0]);
      const res = await fetch(`/api/v1/batches/${batch.id}/upload`, { method: 'POST', body: form });
      const data = await readJsonResponse<{
        status?: string;
        error?: string;
        errors?: ValidationError[];
        error_count?: number;
        errors_truncated?: boolean;
        gl_rows?: number;
        fineract_rows?: number;
        ledger_rows?: number;
        three_way?: boolean;
      }>(res);
      if (!res.ok) {
        let errors = parseValidationErrors(data.errors);
        const totalErrors = data.error_count ?? errors.length;
        if (data.errors_truncated) {
          try {
            const failedBatch = await api<Batch>(`/api/v1/batches/${batch.id}`);
            errors = parseValidationErrors(failedBatch.error_report);
          } catch {
            // Keep capped errors from the upload response.
          }
        }
        if (errors.length > 0 || totalErrors > 0) {
          validationErrors = errors;
          failedBatchId = batch.id;
          error = `Upload failed — ${(totalErrors || errors.length).toLocaleString()} validation errors. See details below.`;
        } else {
          error = data.error ?? 'Upload failed';
        }
        return;
      }
      const reconRes = await fetch(`/api/v1/batches/${batch.id}/run-recon`, { method: 'POST' });
      if (!reconRes.ok) {
        const reconErr = await readJsonResponse<{ error?: string }>(reconRes).catch(() => ({
          error: reconRes.statusText
        }));
        throw new Error(reconErr.error ?? 'Reconciliation failed after upload');
      }
      await fetch(`/api/v1/batches/${batch.id}/run-loan-integrity`, { method: 'POST' });
      message = `Batch uploaded and reconciled (${data.gl_rows} GL, ${data.fineract_rows} Fineract rows)`;
      await goto(`/batches/${batch.id}`);
    } catch (e) {
      error = e instanceof Error ? e.message : 'Upload failed';
    } finally {
      loading = false;
    }
  }
</script>

<div class="space-y-6">
  <div>
    <h1 class="text-3xl font-bold tracking-tight">Upload Batch</h1>
    <p class="text-muted-foreground mt-1">Create a new GL ↔ Fineract reconciliation batch.</p>
  </div>

  <Card>
    <CardHeader>
      <CardTitle class="flex items-center gap-2"><UploadIcon class="size-5" /> CSV Upload</CardTitle>
      <CardDescription>Validation runs before any rows are stored. Failed batches produce a row-level error report.</CardDescription>
    </CardHeader>
    <CardContent>
      <form class="space-y-6" onsubmit={(e) => { e.preventDefault(); upload(); }}>
        <div class="space-y-2">
          <Label for="profile">Connection Profile</Label>
          <select
            id="profile"
            bind:value={selectedProfileId}
            onchange={onProfileChange}
            class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <option value="">No profile (not recommended — ADJ/COM GL rows included)</option>
            {#each profiles as p}
              <option value={p.id}>{p.name} — {p.base_url}{getDefaultProfileId() === p.id ? ' (default)' : ''}</option>
            {/each}
          </select>
          {#if profiles.length === 0}
            <p class="text-xs text-muted-foreground">
              No profiles configured. <a href="/settings" class="underline">Create one in Config</a> to enable batch automation and profile-specific recon thresholds.
            </p>
          {:else}
            <p class="text-xs text-muted-foreground">
              Your selection is saved as the default for future uploads. Change the default anytime in <a href="/settings" class="underline">Config</a>.
            </p>
          {/if}
        </div>

        <div class="grid gap-4 md:grid-cols-2">
          <div class="space-y-2 rounded-lg border border-dashed p-4">
            <Label for="gl" class="flex items-center gap-2"><FileSpreadsheet class="size-4" /> GL Transaction CSV</Label>
            <Input id="gl" type="file" accept=".csv" bind:files={glFile} />
          </div>
          <div class="space-y-2 rounded-lg border border-dashed p-4">
            <Label for="fin" class="flex items-center gap-2"><FileSpreadsheet class="size-4" /> Fineract Transaction CSV</Label>
            <Input id="fin" type="file" accept=".csv" bind:files={finFile} />
          </div>
        </div>
        <Button type="submit" disabled={loading} class="w-full sm:w-auto">
          {loading ? 'Processing…' : 'Upload & Run Recon'}
        </Button>
      </form>
      {#if error}<p class="mt-4 rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
      {#if message}<p class="mt-4 rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}
    </CardContent>
  </Card>

  {#if validationErrors.length > 0}
    <ValidationErrorsPanel errors={validationErrors} batchId={failedBatchId} />
  {/if}

  <Card>
    <CardHeader>
      <CardTitle>Expected Schemas</CardTitle>
    </CardHeader>
    <CardContent class="space-y-2 text-sm text-muted-foreground">
      <p><span class="font-medium text-foreground">GL:</span> entry_id, account_code, reference_id, amount, currency, posting_date, value_date, narration</p>
      <p><span class="font-medium text-foreground">Fineract:</span> loan_id, client_id, total_payable, loan_disbursement_date, gl_account_mapping; optional: transaction_id, transaction_type, amount, transaction_date</p>
      <p class="text-xs"><span class="font-medium text-foreground">amount</span> — one customer payment per transaction (omit when the loan has no repayments yet). <span class="font-medium text-foreground">total_payable</span> — full loan-cycle payable (same value on every row for a loan; must be consistent per loan_id).</p>
    </CardContent>
  </Card>
</div>
