import { useCallback, useEffect, useMemo, useRef } from 'react'
import CodeMirror, { type ReactCodeMirrorRef } from '@uiw/react-codemirror'
import { yaml } from '@codemirror/lang-yaml'
import { linter, setDiagnostics } from '@codemirror/lint'
import { EditorView } from '@codemirror/view'
import { defaultHighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { oneDarkHighlightStyle } from '@codemirror/theme-one-dark'
import { toEditorDiagnostics } from '../lib/lint'
import type { Diagnostic } from '../types'

interface Props {
  value: string
  onChange: (v: string) => void
  diagnostics: Diagnostic[]
  jumpToLine: number | null
  onJumped: () => void
  dark: boolean
}

/** Editor chrome from the Sluicio tokens; works in both theme modes. */
function chromeTheme(dark: boolean) {
  return EditorView.theme(
    {
      '&': { backgroundColor: 'var(--surface-2)', color: 'var(--ink)' },
      '.cm-gutters': {
        backgroundColor: 'var(--surface-2)',
        color: 'var(--muted)',
        borderRight: '1px solid var(--border)',
      },
      '.cm-activeLine': { backgroundColor: 'var(--surface-3)' },
      '.cm-activeLineGutter': { backgroundColor: 'var(--surface-3)', color: 'var(--primary)' },
      // Selection needs real contrast against the editor surface — the
      // soft tint is invisible in dark mode. --focus is 35%-alpha azure,
      // strong enough to see while keeping the text readable.
      '.cm-selectionBackground, &.cm-focused .cm-selectionBackground': {
        backgroundColor: 'var(--focus) !important',
      },
      '.cm-content ::selection': { backgroundColor: 'var(--focus)' },
      '.cm-cursor': { borderLeftColor: 'var(--primary)' },
      '.cm-lintRange-error': { textDecoration: 'underline wavy var(--err)' },
      '.cm-lintRange-warning': { textDecoration: 'underline wavy var(--warn)' },
    },
    { dark },
  )
}

/** Read-only, syntax-highlighted configuration view for embeds. */
export function ConfigViewer({ value, dark }: { value: string; dark: boolean }) {
  const extensions = useMemo(
    () => [yaml(), chromeTheme(dark), syntaxHighlighting(dark ? oneDarkHighlightStyle : defaultHighlightStyle)],
    [dark],
  )
  return (
    <CodeMirror
      value={value}
      editable={false}
      theme="none"
      extensions={extensions}
      height="100%"
      style={{ height: '100%' }}
      basicSetup={{ lineNumbers: true, foldGutter: false, highlightActiveLine: false }}
    />
  )
}

export function Editor({ value, onChange, diagnostics, jumpToLine, onJumped, dark }: Props) {
  const ref = useRef<ReactCodeMirrorRef>(null)
  const diagnosticsRef = useRef(diagnostics)
  diagnosticsRef.current = diagnostics
  // The diagnostics come from the validator, not from a lint source: each
  // new set replaces the markers in the editor, an empty one clears them.
  // A linter() source would only run again on a document change, so it
  // left the markers of the last edit standing once the errors were gone.
  // linter(null) keeps the lint state in the editor's configuration, so it
  // survives a reconfiguration such as a theme change.
  const extensions = useMemo(
    () => [
      yaml(),
      linter(null),
      chromeTheme(dark),
      syntaxHighlighting(dark ? oneDarkHighlightStyle : defaultHighlightStyle),
    ],
    [dark],
  )

  const showDiagnostics = useCallback((view: EditorView, diags: Diagnostic[]) => {
    view.dispatch(setDiagnostics(view.state, toEditorDiagnostics(view.state.doc, diags)))
  }, [])

  useEffect(() => {
    const view = ref.current?.view
    if (view) showDiagnostics(view, diagnostics)
  }, [diagnostics, extensions, showDiagnostics])

  useEffect(() => {
    const view = ref.current?.view
    if (view && jumpToLine && jumpToLine >= 1 && jumpToLine <= view.state.doc.lines) {
      const pos = view.state.doc.line(jumpToLine).from
      view.dispatch({
        selection: { anchor: pos },
        effects: EditorView.scrollIntoView(pos, { y: 'center' }),
      })
      view.focus()
      onJumped()
    }
  }, [jumpToLine, onJumped])

  return (
    <div className="editor-wrap">
      <CodeMirror
        ref={ref}
        value={value}
        onChange={onChange}
        theme="none"
        extensions={extensions}
        onCreateEditor={(view) => showDiagnostics(view, diagnosticsRef.current)}
        height="100%"
        style={{ height: '100%' }}
        basicSetup={{ foldGutter: true, highlightActiveLine: true, bracketMatching: true }}
        placeholder="# Paste your OpenTelemetry Collector configuration here…"
      />
    </div>
  )
}
