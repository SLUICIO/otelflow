import { describe, expect, it } from 'vitest'
import { EditorState, Text } from '@codemirror/state'
import { diagnosticCount, forEachDiagnostic, linter, setDiagnostics } from '@codemirror/lint'
import type { Diagnostic } from '../types'
import { toEditorDiagnostics } from './lint'

const CONFIG = `processors:
  batch: {send_batch_max_size: 128}
exporters:
  debug:
`

const batchError: Diagnostic = {
  severity: 'error',
  message: 'send_batch_max_size (128) must be greater than or equal to send_batch_size, which defaults to 8192.',
  hint: 'Raise send_batch_max_size to at least send_batch_size, or set send_batch_size lower.',
  line: 2,
  column: 11,
}

describe('toEditorDiagnostics', () => {
  it('marks from the column to the end of the line, with the hint', () => {
    const doc = Text.of(CONFIG.split('\n'))
    const [d] = toEditorDiagnostics(doc, [batchError])
    expect(doc.sliceString(d.from, d.to)).toBe('send_batch_max_size: 128}')
    expect(d.severity).toBe('error')
    expect(d.message).toBe(`${batchError.message}\n${batchError.hint}`)
  })

  it('leaves out what has no line in the text', () => {
    const doc = Text.of(CONFIG.split('\n'))
    const out = toEditorDiagnostics(doc, [
      { severity: 'warning', message: 'no line' },
      { severity: 'error', message: 'past the end', line: 99 },
      { severity: 'info', message: 'column past the end', line: 4, column: 40 },
    ])
    expect(out).toHaveLength(1)
    expect(out[0]).toMatchObject({ severity: 'info', from: doc.line(4).to, to: doc.line(4).to })
  })
})

// The editor shows each new set of diagnostics in place of the last; an
// empty set, once the error is fixed, clears the marker.
describe('setDiagnostics with the converted diagnostics', () => {
  it('replaces and clears the markers', () => {
    let state = EditorState.create({ doc: CONFIG, extensions: [linter(null)] })
    state = state.update(setDiagnostics(state, toEditorDiagnostics(state.doc, [batchError]))).state
    expect(diagnosticCount(state)).toBe(1)

    // The user fixes the value; the validator then reports nothing.
    const at = CONFIG.indexOf('128')
    state = state.update({ changes: { from: at, to: at + 3, insert: '8192' } }).state
    state = state.update(setDiagnostics(state, toEditorDiagnostics(state.doc, []))).state
    expect(diagnosticCount(state)).toBe(0)
    let left = 0
    forEachDiagnostic(state, () => left++)
    expect(left).toBe(0)
  })
})
