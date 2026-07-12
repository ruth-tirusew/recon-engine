export type ValidationError = {
  row: number;
  column?: string;
  message: string;
};

export type ValidationErrorSummary = {
  byColumn: Array<{ column: string; count: number }>;
  byMessage: Array<{ message: string; count: number }>;
};

export function parseValidationErrors(raw: unknown): ValidationError[] {
  if (!raw) return [];
  if (Array.isArray(raw)) return raw as ValidationError[];
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw);
      return Array.isArray(parsed) ? (parsed as ValidationError[]) : [];
    } catch {
      return [];
    }
  }
  return [];
}

export function summarizeValidationErrors(errors: ValidationError[]): ValidationErrorSummary {
  const columnCounts = new Map<string, number>();
  const messageCounts = new Map<string, number>();

  for (const err of errors) {
    const column = err.column?.trim() || (err.row === 0 ? 'header' : '—');
    columnCounts.set(column, (columnCounts.get(column) ?? 0) + 1);
    messageCounts.set(err.message, (messageCounts.get(err.message) ?? 0) + 1);
  }

  const byColumn = [...columnCounts.entries()]
    .map(([column, count]) => ({ column, count }))
    .sort((a, b) => b.count - a.count);

  const byMessage = [...messageCounts.entries()]
    .map(([message, count]) => ({ message, count }))
    .sort((a, b) => b.count - a.count)
    .slice(0, 8);

  return { byColumn, byMessage };
}

export function downloadValidationErrorsCsv(errors: ValidationError[], filename = 'validation-errors.csv') {
  const escape = (value: string) => {
    if (/[",\n]/.test(value)) return `"${value.replace(/"/g, '""')}"`;
    return value;
  };

  const lines = ['row,column,message'];
  for (const err of errors) {
    lines.push([String(err.row), escape(err.column ?? ''), escape(err.message)].join(','));
  }

  const blob = new Blob([lines.join('\n')], { type: 'text/csv;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
