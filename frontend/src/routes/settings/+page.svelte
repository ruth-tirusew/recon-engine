<script lang="ts">
  import { onMount } from 'svelte';
  import { api, type ConnectionProfile, type ExcludedReconPeriod, type ReconExclusions } from '$lib/api';
  import { getDefaultProfileId, setDefaultProfileId } from '$lib/profile-preference';
  import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '$lib/components/ui/card';
  import { Button } from '$lib/components/ui/button';
  import { Input } from '$lib/components/ui/input';
  import { Label } from '$lib/components/ui/label';
  import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '$lib/components/ui/table';
  import DataTablePagination from '$lib/components/ui/data-table-pagination.svelte';
  import { paginateSlice } from '$lib/pagination';
  import { Skeleton } from '$lib/components/ui/skeleton';
  import { Badge } from '$lib/components/ui/badge';

  let profiles = $state<ConnectionProfile[]>([]);
  let loading = $state(true);
  let profilePage = $state(1);
  let profilePageSize = $state(25);
  let error = $state('');
  let message = $state('');
  let showForm = $state(false);
  let editingId = $state<string | null>(null);
  let defaultProfileId = $state('');

  let name = $state('');
  let baseUrl = $state('');
  let authMode = $state<'BASIC' | 'OAUTH2_KEYCLOAK'>('BASIC');
  let tenantId = $state('default');
  let lagHours = $state(48);
  let driftDays = $state(1);
  let username = $state('');
  let password = $state('');
  let oauthTokenUrl = $state('');
  let oauthClientId = $state('');
  let oauthClientSecret = $state('');
  let oauthRealm = $state('');
  let excludedPeriods = $state<ExcludedReconPeriod[]>([]);
  let includedTrnCodes = $state('');
  let excludedTrnCodes = $state('');

  function parseCodeList(value: string): string[] {
    return value
      .split(/[,;\s]+/)
      .map((c) => c.trim().toUpperCase())
      .filter(Boolean);
  }

  function codesToString(codes?: string[]): string {
    return (codes ?? []).join(', ');
  }

  function resetExclusions() {
    excludedPeriods = [];
    includedTrnCodes = '';
    excludedTrnCodes = '';
  }

  function loadExclusions(exclusions?: ReconExclusions) {
    excludedPeriods = (exclusions?.excluded_recon_periods ?? []).map((p) => ({
      from: p.from,
      to: p.to,
      reason: p.reason ?? ''
    }));
    includedTrnCodes = codesToString(exclusions?.included_gl_trn_codes);
    excludedTrnCodes = codesToString(exclusions?.excluded_gl_trn_codes);
  }

  function buildReconExclusions(): ReconExclusions {
    const periods = excludedPeriods
      .filter((p) => p.from.trim() && p.to.trim())
      .map((p) => ({
        from: p.from.trim(),
        to: p.to.trim(),
        reason: p.reason?.trim() || undefined
      }));
    const included = parseCodeList(includedTrnCodes);
    const excluded = parseCodeList(excludedTrnCodes);
    return {
      excluded_recon_periods: periods.length > 0 ? periods : undefined,
      included_gl_trn_codes: included.length > 0 ? included : undefined,
      excluded_gl_trn_codes: excluded.length > 0 ? excluded : undefined
    };
  }

  function addExcludedPeriod() {
    excludedPeriods = [...excludedPeriods, { from: '', to: '', reason: '' }];
  }

  function removeExcludedPeriod(index: number) {
    excludedPeriods = excludedPeriods.filter((_, i) => i !== index);
  }

  function resetForm() {
    editingId = null;
    name = '';
    baseUrl = '';
    authMode = 'BASIC';
    tenantId = 'default';
    lagHours = 48;
    driftDays = 1;
    username = '';
    password = '';
    oauthTokenUrl = '';
    oauthClientId = '';
    oauthClientSecret = '';
    oauthRealm = '';
    resetExclusions();
  }

  function startCreate() {
    resetForm();
    showForm = true;
  }

  function startEdit(profile: ConnectionProfile) {
    editingId = profile.id;
    name = profile.name;
    baseUrl = profile.base_url;
    authMode = profile.auth_mode;
    tenantId = profile.fineract_tenant_id;
    lagHours = profile.gl_posting_lag_threshold_hours;
    driftDays = profile.day_drift_tolerance_days;
    username = '';
    password = '';
    oauthTokenUrl = '';
    oauthClientId = '';
    oauthClientSecret = '';
    oauthRealm = '';
    loadExclusions(profile.recon_exclusions);
    showForm = true;
    message = '';
    error = '';
  }

  function cancelForm() {
    showForm = false;
    resetForm();
  }

  async function load() {
    loading = true;
    error = '';
    try {
      profiles = (await api<ConnectionProfile[]>('/api/v1/profiles')) ?? [];
      defaultProfileId = getDefaultProfileId();
      if (defaultProfileId && !profiles.some((p) => p.id === defaultProfileId)) {
        defaultProfileId = '';
        setDefaultProfileId('');
      }
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to load profiles';
    } finally {
      loading = false;
    }
  }

  onMount(load);

  const paginatedProfiles = $derived(paginateSlice(profiles, profilePage, profilePageSize));

  function buildBody(): Record<string, unknown> {
    const body: Record<string, unknown> = {
      name: name.trim(),
      base_url: baseUrl.trim(),
      auth_mode: authMode,
      fineract_tenant_id: tenantId.trim() || 'default',
      gl_posting_lag_threshold_hours: Number(lagHours) || 48,
      day_drift_tolerance_days: Number(driftDays) || 1,
      recon_exclusions: buildReconExclusions()
    };
    if (authMode === 'BASIC') {
      const basic: Record<string, string> = {};
      if (username.trim()) basic.username = username.trim();
      if (password) basic.password = password;
      if (Object.keys(basic).length > 0) body.basic = basic;
    } else {
      const oauth2: Record<string, string> = {};
      if (oauthTokenUrl.trim()) oauth2.token_url = oauthTokenUrl.trim();
      if (oauthClientId.trim()) oauth2.client_id = oauthClientId.trim();
      if (oauthClientSecret) oauth2.client_secret = oauthClientSecret;
      if (oauthRealm.trim()) oauth2.realm = oauthRealm.trim();
      if (Object.keys(oauth2).length > 0) body.oauth2 = oauth2;
    }
    return body;
  }

  async function saveProfile() {
    error = '';
    message = '';
    if (!name.trim() || !baseUrl.trim()) {
      error = 'Name and base URL are required';
      return;
    }
    if (!editingId && authMode === 'BASIC' && (!username.trim() || !password)) {
      error = 'Username and password are required for new basic auth profiles';
      return;
    }
    if (!editingId && authMode === 'OAUTH2_KEYCLOAK' && (!oauthClientId.trim() || !oauthClientSecret)) {
      error = 'OAuth2 client ID and secret are required for new profiles';
      return;
    }

    try {
      const body = buildBody();
      if (editingId) {
        await api(`/api/v1/profiles/${editingId}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        });
        message = 'Connection profile updated';
      } else {
        await api('/api/v1/profiles', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        });
        message = 'Connection profile created';
      }
      showForm = false;
      resetForm();
      await load();
    } catch (e) {
      error = e instanceof Error ? e.message : 'Failed to save profile';
    }
  }

  function chooseDefault(id: string) {
    defaultProfileId = id;
    setDefaultProfileId(id);
    message = id ? 'Default profile updated' : 'Default profile cleared';
  }
</script>

<div class="space-y-6">
  <div class="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
    <div>
      <h1 class="text-3xl font-bold tracking-tight">Configuration</h1>
      <p class="text-muted-foreground mt-1">Manage Fineract connection profiles and choose the default for new batches.</p>
    </div>
    <Button onclick={() => (showForm ? cancelForm() : startCreate())}>{showForm ? 'Cancel' : 'New Profile'}</Button>
  </div>

  {#if error}<p class="rounded-sm bg-destructive/10 px-4 py-3 text-sm text-destructive">{error}</p>{/if}
  {#if message}<p class="rounded-sm bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{message}</p>{/if}

  {#if showForm}
    <Card>
      <CardHeader>
        <CardTitle>{editingId ? 'Edit Connection Profile' : 'Create Connection Profile'}</CardTitle>
        <CardDescription>
          {#if editingId}
            Leave credential fields blank to keep the current values.
          {:else}
            Credentials are encrypted at rest.
          {/if}
        </CardDescription>
      </CardHeader>
      <CardContent class="grid gap-4 sm:grid-cols-2">
        <div class="space-y-2"><Label>Name</Label><Input bind:value={name} placeholder="Production Fineract" /></div>
        <div class="space-y-2"><Label>Base URL</Label><Input bind:value={baseUrl} placeholder="https://fineract.example.com" /></div>
        <div class="space-y-2">
          <Label>Auth Mode</Label>
          <select bind:value={authMode} class="flex h-9 w-full rounded-sm border border-input bg-background px-3 py-1 text-sm">
            <option value="BASIC">Basic Auth</option>
            <option value="OAUTH2_KEYCLOAK">OAuth2 / Keycloak</option>
          </select>
        </div>
        <div class="space-y-2"><Label>Tenant ID</Label><Input bind:value={tenantId} /></div>
        <div class="space-y-2"><Label>GL Lag Threshold (hours)</Label><Input type="number" bind:value={lagHours} /></div>
        <div class="space-y-2"><Label>Day Drift Tolerance (days)</Label><Input type="number" bind:value={driftDays} /></div>

        <div class="sm:col-span-2 space-y-3 rounded-md border p-4">
          <div>
            <p class="text-sm font-medium">Recon Exclusions</p>
            <p class="text-xs text-muted-foreground mt-1">
              Known unreliable calendar days are flagged as informational (excluded from net variance and actions).
              GL Trn Codes outside scope are skipped during matching.
            </p>
          </div>

          <div class="space-y-2">
            <Label>Included GL Trn Codes (allowlist)</Label>
            <Input bind:value={includedTrnCodes} placeholder="ANP" />
            <p class="text-xs text-muted-foreground">Comma-separated. When set, only these codes participate in recon (e.g. ANP for principal repayments).</p>
          </div>

          <div class="space-y-2">
            <Label>Excluded GL Trn Codes (blocklist)</Label>
            <Input bind:value={excludedTrnCodes} placeholder="APF, ADJ, COM" />
            <p class="text-xs text-muted-foreground">Used only when allowlist is empty.</p>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <Label>Excluded recon periods</Label>
              <Button type="button" variant="outline" size="sm" onclick={addExcludedPeriod}>Add period</Button>
            </div>
            {#each excludedPeriods as period, index}
              <div class="grid gap-2 sm:grid-cols-[1fr_1fr_1fr_auto] items-end">
                <div class="space-y-1">
                  <Label class="text-xs">From</Label>
                  <Input type="date" bind:value={period.from} />
                </div>
                <div class="space-y-1">
                  <Label class="text-xs">To</Label>
                  <Input type="date" bind:value={period.to} />
                </div>
                <div class="space-y-1">
                  <Label class="text-xs">Reason</Label>
                  <Input bind:value={period.reason} placeholder="Year-end cutover" />
                </div>
                <Button type="button" variant="ghost" size="sm" onclick={() => removeExcludedPeriod(index)}>Remove</Button>
              </div>
            {:else}
              <p class="text-xs text-muted-foreground">No excluded periods configured.</p>
            {/each}
          </div>
        </div>

        {#if authMode === 'BASIC'}
          <div class="space-y-2"><Label>Username</Label><Input bind:value={username} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
          <div class="space-y-2"><Label>Password</Label><Input type="password" bind:value={password} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
        {:else}
          <div class="space-y-2"><Label>Token URL</Label><Input bind:value={oauthTokenUrl} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
          <div class="space-y-2"><Label>Client ID</Label><Input bind:value={oauthClientId} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
          <div class="space-y-2"><Label>Client Secret</Label><Input type="password" bind:value={oauthClientSecret} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
          <div class="space-y-2"><Label>Realm</Label><Input bind:value={oauthRealm} placeholder={editingId ? 'Leave blank to keep current' : ''} /></div>
        {/if}
        <div class="sm:col-span-2 flex gap-2">
          <Button onclick={saveProfile}>{editingId ? 'Update Profile' : 'Save Profile'}</Button>
          <Button variant="outline" onclick={cancelForm}>Cancel</Button>
        </div>
      </CardContent>
    </Card>
  {/if}

  <Card>
    <CardHeader>
      <CardTitle>Connection Profiles</CardTitle>
      <CardDescription>{profiles.length} configured · default is pre-selected on Upload</CardDescription>
    </CardHeader>
    <CardContent class="space-y-0">
      {#if loading}
        <Skeleton class="h-32" />
      {:else}
        <div class="rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Default</TableHead>
                <TableHead>Name</TableHead>
                <TableHead>Base URL</TableHead>
                <TableHead>Auth</TableHead>
                <TableHead>Tenant</TableHead>
                <TableHead class="text-right">Lag / Drift</TableHead>
                <TableHead class="text-right">Actions</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {#each paginatedProfiles as p}
                <TableRow>
                  <TableCell>
                    <input
                      type="radio"
                      name="default-profile"
                      checked={defaultProfileId === p.id}
                      onchange={() => chooseDefault(p.id)}
                      aria-label="Set {p.name} as default"
                    />
                  </TableCell>
                  <TableCell class="font-medium">
                    {p.name}
                    {#if defaultProfileId === p.id}
                      <Badge variant="secondary" class="ml-2">Default</Badge>
                    {/if}
                  </TableCell>
                  <TableCell class="text-muted-foreground text-sm">{p.base_url}</TableCell>
                  <TableCell><Badge variant="outline">{p.auth_mode}</Badge></TableCell>
                  <TableCell class="font-mono text-xs">{p.fineract_tenant_id}</TableCell>
                  <TableCell class="text-right tabular-nums text-sm">{p.gl_posting_lag_threshold_hours}h / {p.day_drift_tolerance_days}d</TableCell>
                  <TableCell class="text-right">
                    <Button variant="ghost" size="sm" onclick={() => startEdit(p)}>Edit</Button>
                  </TableCell>
                </TableRow>
              {:else}
                <TableRow><TableCell colspan={7} class="text-muted-foreground">No profiles yet. Create one to enable batch automation.</TableCell></TableRow>
              {/each}
            </TableBody>
          </Table>
        </div>
        <DataTablePagination
          bind:page={profilePage}
          bind:pageSize={profilePageSize}
          totalItems={profiles.length}
        />
        {#if profiles.length > 0 && defaultProfileId}
          <div class="mt-4">
            <Button variant="outline" size="sm" onclick={() => chooseDefault('')}>Clear default profile</Button>
          </div>
        {/if}
      {/if}
    </CardContent>
  </Card>
</div>
