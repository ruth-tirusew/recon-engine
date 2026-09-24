import type { MappingField } from '$lib/api';

/** Reads and splits the header row of a CSV file in the browser. */
export async function readCsvHeader(file: File): Promise<string[]> {
  const text = await file.slice(0, 64 * 1024).text();
  const line = text.replace(/^﻿/, '').split(/\r?\n/, 1)[0] ?? '';
  if (!line.trim()) throw new Error('The sample file has no header row');
  return splitCsvLine(line)
    .map((h) => h.trim())
    .filter(Boolean);
}

function splitCsvLine(line: string): string[] {
  const out: string[] = [];
  let cur = '';
  let quoted = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (quoted) {
      if (ch === '"' && line[i + 1] === '"') {
        cur += '"';
        i++;
      } else if (ch === '"') {
        quoted = false;
      } else {
        cur += ch;
      }
    } else if (ch === '"') {
      quoted = true;
    } else if (ch === ',') {
      out.push(cur);
      cur = '';
    } else {
      cur += ch;
    }
  }
  out.push(cur);
  return out;
}

const squash = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, '');

/** Suggests the header whose name matches the field key or label, ignoring case and punctuation. */
export function suggestColumn(field: MappingField, headers: string[]): string | undefined {
  const targets = new Set([squash(field.key), squash(field.label)]);
  return headers.find((h) => targets.has(squash(h)));
}
