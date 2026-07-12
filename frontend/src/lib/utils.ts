import { type ClassValue, clsx } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

export function isValidUUID(value: string | undefined | null): value is string {
  return typeof value === 'string' && uuidPattern.test(value);
}

export function formatCurrency(value: number, currency = 'ETB') {
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency,
    maximumFractionDigits: 0
  }).format(value);
}

export function formatNumber(value: number) {
  return new Intl.NumberFormat('en-US').format(value);
}

export function formatPercent(part: number, total: number) {
  if (total === 0) return '0%';
  return `${((part / total) * 100).toFixed(1)}%`;
}

export function getLoanIdFromEvidence(evidence: Record<string, unknown> | undefined): string {
  if (!evidence) return '';
  if (typeof evidence.loan_id === 'string' && evidence.loan_id) return evidence.loan_id;
  if (typeof evidence.possible_loan_id === 'string' && evidence.possible_loan_id) return evidence.possible_loan_id;
  if (typeof evidence.loan_a === 'string' && evidence.loan_a) return evidence.loan_a;
  return '';
}

export function unassociatedFromSummary(summary: {
  unassociated_account_count?: number;
  unassociated_account_value?: number;
  by_issue_type: Record<string, { total: number; value: number }>;
}) {
  const issue = summary.by_issue_type[UNASSOCIATED_GL_ACCOUNT];
  return {
    count: summary.unassociated_account_count ?? issue?.total ?? 0,
    value: summary.unassociated_account_value ?? issue?.value ?? 0
  };
}

export const UNASSOCIATED_GL_ACCOUNT = 'UNASSOCIATED_GL_ACCOUNT';
export const MISSING_IN_FINERACT = 'MISSING_IN_FINERACT';
export const MISSING_IN_GL = 'MISSING_IN_GL';
export const OVERPAYMENT = 'OVERPAYMENT';

export function splitVarianceMetrics(cumulative: { issue_code: string; open_count: number; open_value: number }[]) {
  const unassociated = cumulative.find((c) => c.issue_code === UNASSOCIATED_GL_ACCOUNT);
  const unassociatedCount = unassociated?.open_count ?? 0;
  const unassociatedValue = unassociated?.open_value ?? 0;
  const missingInFineract = cumulative.find((c) => c.issue_code === MISSING_IN_FINERACT)?.open_value ?? 0;
  const missingInGL = cumulative.find((c) => c.issue_code === MISSING_IN_GL)?.open_value ?? 0;
  const overpayment = cumulative.find((c) => c.issue_code === OVERPAYMENT)?.open_value ?? 0;
  return buildExposureMetrics({
    missingInFineract,
    missingInGL,
    overpayment,
    unassociatedValue,
    unassociatedCount
  });
}

/** Decompose mismatch exposure so unmapped GL is not double-counted in headlines. */
export function buildExposureMetrics(input: {
  missingInFineract: number;
  missingInGL: number;
  overpayment: number;
  unassociatedValue: number;
  unassociatedCount?: number;
}) {
  const { missingInFineract, missingInGL, overpayment, unassociatedValue } = input;
  const mappedMissingInFineract = Math.max(0, missingInFineract - unassociatedValue);
  const totalMismatch = missingInFineract + missingInGL + overpayment;
  const loanLinkedExposure = mappedMissingInFineract + missingInGL + overpayment;
  return {
    netVariance: totalMismatch,
    totalMismatch,
    loanLinkedExposure,
    mappedMissingInFineract,
    missingInFineract,
    missingInGL,
    overpayment,
    totalOverpaidAmount: overpayment,
    unassociatedCount: input.unassociatedCount ?? 0,
    unassociatedValue
  };
}

export const issueLabels: Record<string, string> = {
  DAY_DRIFT: 'Day Drift',
  MISSING_IN_FINERACT: 'Missing in Fineract',
  MISSING_IN_GL: 'Missing in GL',
  DUPLICATE_ACTIVE_LOAN: 'Duplicate Loan',
  ERRONEOUS_REOPEN: 'Erroneous Reopen',
  needs_manual_review: 'Manual Review',
  genuine_sequential_loans: 'Sequential Loans',
  UNASSOCIATED_GL_ACCOUNT: 'Unassociated GL Account',
  OVERPAYMENT: 'Overpayment',
  MISSING_IN_LEDGER: 'Missing in Ledger',
  ORPHAN_IN_LEDGER: 'Orphan in Ledger',
  ORPHAN_IN_FINERACT: 'Orphan in Fineract',
  ORPHAN_IN_GL: 'Orphan in GL',
  THREE_WAY_AMOUNT_MISMATCH: 'Three-Way Amount Mismatch'
};

export const issueColors: Record<string, string> = {
  DAY_DRIFT: 'bg-amber-500',
  MISSING_IN_FINERACT: 'bg-rose-500',
  MISSING_IN_GL: 'bg-red-600',
  DUPLICATE_ACTIVE_LOAN: 'bg-violet-500',
  ERRONEOUS_REOPEN: 'bg-orange-500',
  needs_manual_review: 'bg-slate-500',
  genuine_sequential_loans: 'bg-emerald-500',
  UNASSOCIATED_GL_ACCOUNT: 'bg-fuchsia-500',
  OVERPAYMENT: 'bg-orange-600',
  MISSING_IN_LEDGER: 'bg-purple-600',
  ORPHAN_IN_LEDGER: 'bg-purple-400',
  ORPHAN_IN_FINERACT: 'bg-pink-500',
  ORPHAN_IN_GL: 'bg-pink-700',
  THREE_WAY_AMOUNT_MISMATCH: 'bg-yellow-600'
};

export const statusLabels: Record<string, string> = {
  OPEN: 'Confirmed Break',
  RESOLVED: 'Resolved',
  AWAITING_GL_POSTING: 'Awaiting GL Posting',
  INFORMATIONAL: 'Informational'
};

export const statusVariants: Record<string, string> = {
  pending: 'secondary',
  validating: 'secondary',
  validated: 'outline',
  recon_running: 'default',
  recon_complete: 'default',
  failed: 'destructive',
  finalized: 'default',
  OPEN: 'destructive',
  RESOLVED: 'default',
  AWAITING_GL_POSTING: 'secondary',
  INFORMATIONAL: 'outline'
};

export function statusBadgeVariant(status: string): 'destructive' | 'secondary' | 'default' | 'outline' {
  if (status === 'OPEN') return 'destructive';
  if (status === 'AWAITING_GL_POSTING') return 'secondary';
  if (status === 'INFORMATIONAL') return 'outline';
  if (status === 'RESOLVED') return 'default';
  return 'outline';
}

export function formatTrnCodeSummary(codes?: Record<string, number>): string {
  if (!codes || Object.keys(codes).length === 0) return 'None';
  return Object.entries(codes)
    .sort((a, b) => b[1] - a[1])
    .map(([code, count]) => `${code}: ${count.toLocaleString()}`)
    .join(' · ');
}

/** Extract a human-readable failure reason from a Fineract or internal action response. */
export function formatActionError(response?: Record<string, unknown> | string): string {
  if (!response) return '';
  if (typeof response === 'string') {
    const trimmed = response.trim();
    if (!trimmed) return '';
    try {
      return formatActionError(JSON.parse(trimmed) as Record<string, unknown>);
    } catch {
      return trimmed;
    }
  }
  if (typeof response.error === 'string' && response.error) return response.error;
  if (typeof response.defaultUserMessage === 'string' && response.defaultUserMessage) {
    return response.defaultUserMessage;
  }
  if (typeof response.developerMessage === 'string' && response.developerMessage) {
    return response.developerMessage;
  }
  if (Array.isArray(response.errors) && response.errors.length > 0) {
    const first = response.errors[0];
    if (first && typeof first === 'object') {
      const err = first as Record<string, unknown>;
      if (typeof err.defaultUserMessage === 'string' && err.defaultUserMessage) return err.defaultUserMessage;
      if (typeof err.developerMessage === 'string' && err.developerMessage) return err.developerMessage;
    }
  }
  const text = JSON.stringify(response);
  if (text === '{}' || text === 'null') return '';
  return text;
}

export type ActionLike = {
  id?: string;
  action_type?: string;
  status?: string;
  payload_json?: Record<string, unknown>;
};

/** Pre-fix reversal actions used command=undo with no transaction_id. Hide when adjust actions exist. */
export function isObsoleteReversalAction(action: ActionLike, all: ActionLike[]): boolean {
  if (action.action_type !== 'reverse_transaction') return action.status === 'rejected';
  if (action.status === 'rejected') return true;

  const payload = action.payload_json;
  const hasCurrent = all.some(
    (candidate) =>
      candidate.id !== action.id &&
      candidate.action_type === 'reverse_transaction' &&
      candidate.payload_json?.command === 'adjust' &&
      candidate.payload_json?.transaction_id
  );
  if (!hasCurrent) return false;

  return payload?.command === 'undo' || !payload?.transaction_id;
}

export function sortRemediationActions<T extends ActionLike>(actions: T[]): T[] {
  return [...actions].sort((a, b) => {
    const rank = (action: ActionLike) => {
      if (isObsoleteReversalAction(action, actions)) return 3;
      if (action.status === 'dry_run' || action.status === 'proposed') return 0;
      if (action.status === 'approved') return 1;
      if (action.status === 'executed') return 2;
      return 2;
    };
    const diff = rank(a) - rank(b);
    if (diff !== 0) return diff;
    const txA = String(a.payload_json?.transaction_id ?? '');
    const txB = String(b.payload_json?.transaction_id ?? '');
    return txA.localeCompare(txB);
  });
}

export function primaryRemediationAction<T extends ActionLike>(actions: T[]): T | undefined {
  return sortRemediationActions(actions).find((action) => !isObsoleteReversalAction(action, actions));
}

export type FineractActionPayload = {
  loan_id?: string;
  transaction_id?: string;
  command?: string;
  body?: Record<string, unknown>;
  dry_run?: boolean;
};

export function formatFineractCurl(
  payload: FineractActionPayload | undefined,
  profile: { base_url: string; fineract_tenant_id: string } | null | undefined
): string {
  if (!payload?.loan_id || !profile?.base_url) {
    return '# Fineract profile or loan_id unavailable';
  }

  const base = profile.base_url.replace(/\/$/, '');
  const tenant = profile.fineract_tenant_id || 'default';
  let path = '';

  if (payload.command === 'adjust' || payload.command === 'undo') {
    if (!payload.transaction_id) {
      return '# missing transaction_id — cannot build Fineract adjust curl';
    }
    path = `/fineract-provider/api/v1/loans/${payload.loan_id}/transactions/${payload.transaction_id}`;
  } else if (payload.command) {
    path = `/fineract-provider/api/v1/loans/${payload.loan_id}/transactions?command=${encodeURIComponent(payload.command)}`;
  } else {
    return '# unable to derive Fineract endpoint from payload';
  }

  const body = JSON.stringify(payload.body ?? {}, null, 2);
  const escapedBody = body.replace(/'/g, `'\\''`);

  return [
    `curl -X POST '${base}${path}' \\`,
    `  -H 'Content-Type: application/json' \\`,
    `  -H 'Fineract-Platform-TenantId: ${tenant}' \\`,
    `  -u 'USERNAME:PASSWORD' \\`,
    `  -d '${escapedBody}'`
  ].join('\n');
}
