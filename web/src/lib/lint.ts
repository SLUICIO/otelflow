import type { Text } from '@codemirror/state'
import type { Diagnostic as CmDiagnostic } from '@codemirror/lint'
import type { Diagnostic } from '../types'

/**
 * Turns the validator's diagnostics (1-based line and column) into editor
 * ranges in doc: from the column to the end of the line. A diagnostic
 * without a line, or on a line the text no longer has, is left out; the
 * Problems panel still lists it.
 */
export function toEditorDiagnostics(doc: Text, diagnostics: Diagnostic[]): CmDiagnostic[] {
  const out: CmDiagnostic[] = []
  for (const d of diagnostics) {
    if (!d.line || d.line < 1 || d.line > doc.lines) continue
    const line = doc.line(d.line)
    const from = Math.min(line.from + Math.max(0, (d.column ?? 1) - 1), line.to)
    out.push({
      from,
      to: line.to,
      severity: d.severity === 'error' ? 'error' : d.severity === 'warning' ? 'warning' : 'info',
      message: d.message + (d.hint ? `\n${d.hint}` : ''),
    })
  }
  return out
}
