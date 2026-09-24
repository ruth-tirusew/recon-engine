export const API_BASE = import.meta.env.VITE_API_BASE || '';

export async function readJsonResponse<T>(res: Response): Promise<T> {
  const text = await res.text();
  if (!text.trim()) {
    if (res.status === 502 || res.status === 504) {
      throw new Error(
        `Server unavailable (${res.status} ${res.statusText}). Ensure the backend is running.`
      );
    }
    throw new Error(
      `Server returned an empty response (${res.status} ${res.statusText || 'unknown status'}).`
    );
  }
  try {
    return JSON.parse(text) as T;
  } catch {
    const preview = text.length > 200 ? `${text.slice(0, 200)}…` : text;
    throw new Error(`Server returned invalid JSON (${res.status}): ${preview}`);
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, init);
  if (!res.ok) {
    const err = await readJsonResponse<{ error?: string }>(res).catch(() => ({
      error: res.statusText
    }));
    const msg = err.error || res.statusText || `Request failed (${res.status})`;
    if (res.status === 404 && path.includes('/dry-run/approve')) {
      throw new Error('Approve API not found — restart the backend server, then try again');
    }
    throw new Error(msg);
  }
  return readJsonResponse<T>(res);
}

export type ValidationError = {
  row: number;
  column?: string;
  message: string;
};

export type Batch = {
  id: string;
  status: string;
  uploaded_at: string;
  gl_file_ref?: string;
  fineract_file_ref?: string;
  ledger_file_ref?: string;
  connection_profile_id?: string;
  mapping_ids?: Partial<Record<RowSource, string>>;
  error_report?: ValidationError[];
};

export type ReconFlag = {
  id: string;
  batch_id: string;
  issue_code: string;
  severity: string;
  status: string;
  amount?: number;
  gl_reference?: string;
  fineract_reference?: string;
  evidence_json: Record<string, unknown>;
};

export type ExcludedReconPeriod = {
  from: string;
  to: string;
  reason?: string;
};

export type ReconExclusions = {
  excluded_recon_periods?: ExcludedReconPeriod[];
  included_gl_trn_codes?: string[];
  excluded_gl_trn_codes?: string[];
};

export type BatchSummary = {
  batch_id: string;
  status: string;
  total_flags: number;
  open_count: number;
  resolved_count: number;
  informational_count: number;
  informational_value: number;
  net_variance: number;
  total_overpaid_amount: number;
  variance_breakdown: {
    missing_in_fineract: number;
    missing_in_gl: number;
    overpayment: number;
    net_variance: number;
  };
  unassociated_account_count: number;
  unassociated_account_value: number;
  informational: {
    count: number;
    value: number;
    known_unreliable_day_count: number;
    known_unreliable_day_value: number;
    gl_excluded_row_count: number;
    gl_excluded_by_trn_code?: Record<string, number>;
  };
  by_issue_type: Record<string, { total: number; open: number; resolved: number; value: number }>;
};

export type BulkReconResult = {
  results: Array<{
    batch_id: string;
    status: string;
    error?: string;
    run_id?: string;
    counts?: Record<string, unknown>;
    changes_export_id?: string;
    flag_count?: number;
  }>;
};

export type CumulativePosition = {
  issue_code: string;
  open_count: number;
  open_value: number;
  oldest_days: number;
};

export type AgingBucket = {
  issue_code: string;
  bucket: string;
  count: number;
  value: number;
};

export type RuleCondition = {
  field: string;
  operator: string;
  value: number;
};

export type AutomationRule = {
  id: string;
  name: string;
  issue_type: string;
  conditions: RuleCondition[] | null;
  action_type: string;
  requires_approval: boolean;
  enabled: boolean;
  created_at?: string;
};

export type RuleSchema = {
  operators: string[];
  issues: Array<{
    issue_type: string;
    action_types: string[];
    suggested_fields: string[];
    always_requires_approval: boolean;
  }>;
};

export type RowSource = 'GL' | 'FINERACT' | 'LEDGER';

export type MappingField = {
  key: string;
  label: string;
  required: boolean;
  description?: string;
};

export type SourceSchema = {
  source: RowSource;
  label: string;
  fields: MappingField[];
};

export type ColumnMapping = {
  id: string;
  name: string;
  source: RowSource;
  columns: Record<string, string[]> | null;
  defaults: Record<string, string> | null;
  is_default: boolean;
  created_at?: string;
  updated_at?: string;
};

export type ConnectionProfile = {
  id: string;
  name: string;
  base_url: string;
  auth_mode: 'BASIC' | 'OAUTH2_KEYCLOAK';
  fineract_tenant_id: string;
  gl_posting_lag_threshold_hours: number;
  day_drift_tolerance_days: number;
  recon_exclusions: ReconExclusions;
  created_at: string;
  updated_at: string;
};

export type ReconExport = {
  id: string;
  batch_id: string;
  file_ref: string;
  generated_at: string;
};

export type ReconAction = {
  id: string;
  flag_id: string;
  action_type: string;
  payload_json: Record<string, unknown>;
  requires_approval: boolean;
  status: string;
  approved_by?: string;
  approved_at?: string;
  fineract_response?: Record<string, unknown>;
  executed_at?: string;
  created_at: string;
};

export type DryRunReviewItem = {
  flag: ReconFlag;
  actions: ReconAction[];
};

export type DryRunReview = {
  batch_id: string;
  items: DryRunReviewItem[];
  total: number;
};

export type FlagPage = {
  flags: ReconFlag[];
  total: number;
  limit: number;
  offset: number;
};

export type BatchExecuteResult = {
  run_id: string;
  executed: number;
  failed: number;
  skipped: number;
  unknown: number;
  results: ActionExecuteResult[];
};

export type BatchApproveResult = {
  approved: number;
};

export type ActionExecuteResult = {
  action_id: string;
  flag_id: string;
  loan_id?: string;
  action_type?: string;
  payload_json?: Record<string, unknown>;
  old_status: string;
  new_status: string;
  error?: string;
};

export function exportDownloadUrl(exportId: string) {
  return `${API_BASE}/api/v1/exports/${exportId}/download`;
}

export async function downloadExport(exportId: string, filename?: string) {
  const res = await fetch(exportDownloadUrl(exportId));
  if (!res.ok) {
    const err = await readJsonResponse<{ error?: string }>(res).catch(() => ({
      error: res.statusText
    }));
    throw new Error(err.error || res.statusText);
  }
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename ?? `export-${exportId}.csv`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
