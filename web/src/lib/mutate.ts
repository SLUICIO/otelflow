import { isScalar, parseDocument, visit, YAMLMap, YAMLSeq } from 'yaml'
import type { Kind, SectionName } from '../types'
import { KIND_TO_SECTION } from '../types'

/**
 * Comment-preserving surgical edits to the YAML config, built on the yaml
 * Document API. Each function takes the current text and returns new text.
 *
 * The yaml package's node generics are stricter than useful here, so node
 * plumbing goes through a loosely-typed document handle.
 */

/* eslint-disable @typescript-eslint/no-explicit-any */
type Doc = any

// Canonical top-level section order for generated configs.
const TOP_LEVEL_ORDER = ['receivers', 'processors', 'exporters', 'extensions', 'connectors', 'service']

// Serialize with bare nulls (`docker_stats:` instead of `docker_stats: null`)
// and flow lists as collector configurations write them (`[otlp]`, not
// `[ otlp ]`), so an edit changes no line it did not touch.
const TO_STRING = { nullStr: '', flowCollectionPadding: false }

/**
 * Parses the text for an edit, with the comments after an empty value
 * (`batch:`) where they were written. The yaml package gives an empty value
 * every comment up to the next key and writes it on the value's own line, so
 * a comment above the next component would move up to `batch:`.
 *
 * An explicit null ends the value, which leaves the comments that follow to
 * the next node. Comments indented deeper than the key (settings commented
 * out under `batch:`) are the empty value's own.
 */
function parseForEdit(yamlText: string): Doc {
  const plain: Doc = parseDocument(yamlText)
  if (plain.errors.length > 0) return plain

  const own: string[] = []
  let text = ''
  let pos = 0
  visit(plain, {
    Pair(_, pair: any, path: readonly any[]) {
      if (!isEmptyValue(pair, path)) return
      const at: number = pair.value.range[0]
      const keyStart: number = pair.key.range[0]
      const column = keyStart - (yamlText.lastIndexOf('\n', keyStart - 1) + 1)
      const nl = yamlText.indexOf('\n', at)
      const lineEnd = nl === -1 ? yamlText.length : nl + 1
      const [comment, end] = deeperComment(yamlText, lineEnd, column)
      text += yamlText.slice(pos, at) + ' null ' + yamlText.slice(at, lineEnd)
      pos = end
      own.push(comment)
    },
  })
  if (own.length === 0) return plain

  const doc: Doc = parseDocument(text + yamlText.slice(pos))
  // The same pairs in the same order, now with the null written out.
  const empty: any[] = []
  const before: any[] = []
  visit(plain, { Pair: (_, pair: any, path: readonly any[]) => void before.push(isEmptyValue(pair, path)) })
  let i = 0
  visit(doc, { Pair: (_, pair: any) => void (before[i++] && empty.push(pair)) })
  if (doc.errors.length > 0 || i !== before.length) return plain
  empty.forEach((pair, n) => {
    pair.value.source = ''
    if (pair.value.comment) {
      pair.key.comment = pair.value.comment
      pair.value.comment = undefined
    }
    if (own[n]) pair.value.commentBefore = own[n]
  })
  return doc
}

/** Whether pair is a `key:` in a block map with nothing written as its value. */
function isEmptyValue(pair: any, path: readonly any[]): boolean {
  const map = path[path.length - 1]
  return (
    map instanceof YAMLMap && !map.flow && isScalar(pair.key) && !!pair.key.range &&
    isScalar(pair.value) && pair.value.value === null && !pair.value.source && !!pair.value.range
  )
}

/** The comment lines from pos on that are indented deeper than column, as
 * the yaml package holds them (without '#'), and where they end. Blank lines
 * count only between two of them. */
function deeperComment(text: string, pos: number, column: number): [string, number] {
  const lines: string[] = []
  let end = pos
  let blank = 0
  while (pos < text.length) {
    const nl = text.indexOf('\n', pos)
    const next = nl === -1 ? text.length : nl + 1
    const line = text.slice(pos, next).trimEnd()
    const indent = line.length - line.trimStart().length
    if (line === '') blank++
    else if (line[indent] === '#' && indent > column) {
      for (; blank > 0; blank--) lines.push('')
      // A bare '#' is a space to the package; an empty line is a blank one.
      lines.push(line.slice(indent + 1) || ' ')
      end = next
    } else break
    pos = next
  }
  return [lines.join('\n'), end]
}

function ensureMap(doc: Doc, path: string[]): YAMLMap {
  if (!(doc.contents instanceof YAMLMap)) {
    doc.contents = doc.createNode({})
  }
  let current: YAMLMap = doc.contents
  for (let i = 0; i < path.length; i++) {
    const key = path[i]
    let next: unknown = current.get(key, true)
    if (!(next instanceof YAMLMap)) {
      next = doc.createNode({})
      if (i === 0 && TOP_LEVEL_ORDER.includes(key)) {
        insertTopLevelOrdered(doc, current, key, next)
      } else {
        current.set(doc.createNode(key), next)
      }
    }
    // Structural containers (sections, service, pipelines) render as block
    // maps — an empty `{}` re-parses as flow style and would otherwise
    // collapse everything added later onto one line.
    ;(next as YAMLMap).flow = false
    current = next as YAMLMap
  }
  return current
}

// Inserts a new top-level section before the first known section that
// should come after it, so generated configs read in the conventional
// order regardless of the order the user clicked things together.
function insertTopLevelOrdered(doc: Doc, root: YAMLMap, key: string, value: unknown) {
  const rank = TOP_LEVEL_ORDER.indexOf(key)
  let index = root.items.length
  for (let j = 0; j < root.items.length; j++) {
    const existing = String((root.items[j].key as any)?.value ?? '')
    const r = TOP_LEVEL_ORDER.indexOf(existing)
    if (r !== -1 && r > rank) {
      index = j
      break
    }
  }
  root.items.splice(index, 0, doc.createPair(key, value))
}

function configNode(doc: Doc, config: unknown) {
  const empty =
    config === undefined ||
    config === null ||
    (typeof config === 'object' && !Array.isArray(config) && Object.keys(config as object).length === 0)
  return empty ? doc.createNode(null) : doc.createNode(config)
}

/** Adds a component definition and (optionally) references it from pipelines. */
export function addComponent(
  yamlText: string,
  kind: Kind,
  id: string,
  config: unknown,
  opts: {
    pipelines?: string[] // pipeline IDs to attach to (receivers/exporters by kind; exporter side for connectors)
    recvPipelines?: string[] // for connectors: pipelines that consume its output (receiver side)
    enableExtension?: boolean
  } = {},
): string {
  const doc: Doc = parseForEdit(yamlText)
  const section = KIND_TO_SECTION[kind]
  const sectionMap = ensureMap(doc, [section])
  sectionMap.set(doc.createNode(id), configNode(doc, config))

  if (kind === 'extension') {
    if (opts.enableExtension !== false) appendToSeq(doc, ['service', 'extensions'], id)
  } else if (kind === 'receiver' || kind === 'exporter' || kind === 'processor') {
    const role = kind === 'receiver' ? 'receivers' : kind === 'exporter' ? 'exporters' : 'processors'
    for (const p of opts.pipelines ?? []) {
      appendToSeq(doc, ['service', 'pipelines', p, role], id)
    }
  } else if (kind === 'connector') {
    for (const p of opts.pipelines ?? []) {
      appendToSeq(doc, ['service', 'pipelines', p, 'exporters'], id)
    }
    for (const p of opts.recvPipelines ?? []) {
      appendToSeq(doc, ['service', 'pipelines', p, 'receivers'], id)
    }
  }
  return doc.toString(TO_STRING)
}

function appendToSeq(doc: Doc, path: string[], value: string) {
  const parent = ensureMap(doc, path.slice(0, -1))
  const key = path[path.length - 1]
  let seq: unknown = parent.get(key, true)
  if (!(seq instanceof YAMLSeq)) {
    seq = doc.createNode([])
    ;(seq as YAMLSeq).flow = true
    parent.set(doc.createNode(key), seq)
  }
  const s = seq as YAMLSeq
  const exists = s.items.some((it: any) => it?.value === value)
  if (!exists) s.add(doc.createNode(value))
}

/** Adds a pipeline to service.pipelines referencing already-defined components. */
export function addPipeline(
  yamlText: string,
  id: string,
  lists: { receivers: string[]; processors: string[]; exporters: string[] },
): string {
  const doc: Doc = parseForEdit(yamlText)
  ensureMap(doc, ['service', 'pipelines', id])
  for (const r of lists.receivers) appendToSeq(doc, ['service', 'pipelines', id, 'receivers'], r)
  for (const p of lists.processors) appendToSeq(doc, ['service', 'pipelines', id, 'processors'], p)
  for (const e of lists.exporters) appendToSeq(doc, ['service', 'pipelines', id, 'exporters'], e)
  return doc.toString(TO_STRING)
}

/**
 * Sets the config block of an existing component. The new config is merged
 * into the nodes already there: a value that did not change keeps its node,
 * so its quoting, comments and key order survive, and a masked secret
 * ('********') stays exactly as it was written.
 */
export function setComponentConfig(yamlText: string, section: SectionName, id: string, config: unknown): string {
  const doc: Doc = parseForEdit(yamlText)
  const sectionMap = ensureMap(doc, [section])
  const existing = sectionMap.get(id, true)
  sectionMap.set(doc.createNode(id), existing === undefined ? configNode(doc, config) : mergeNode(doc, existing, config))
  return doc.toString(TO_STRING)
}

function isPlainObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function sameValue(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}

/** Returns a node for value, reusing node and its children where they
 * already hold the same value. */
function mergeNode(doc: Doc, node: any, value: unknown): unknown {
  const empty = value === undefined || value === null || (isPlainObject(value) && Object.keys(value).length === 0)
  if (node instanceof YAMLMap && isPlainObject(value) && !empty) {
    for (const pair of [...node.items]) {
      const key = String((pair.key as any)?.value ?? pair.key)
      if (!(key in value)) node.delete(pair.key)
    }
    for (const [k, v] of Object.entries(value)) {
      const child = node.get(k, true)
      if (child === undefined) node.set(doc.createNode(k), configNode(doc, v))
      else node.set(k, mergeNode(doc, child, v))
    }
    return node
  }
  if (node instanceof YAMLSeq && Array.isArray(value)) {
    if (value.length < node.items.length) node.items.splice(value.length)
    value.forEach((v, i) => {
      if (i < node.items.length) node.items[i] = mergeNode(doc, node.items[i], v)
      else node.add(doc.createNode(v))
    })
    return node
  }
  const current = node?.toJSON?.(undefined, { doc }) ?? (node === null ? null : node)
  if (sameValue(current, value ?? null) || (empty && (current === null || sameValue(current, {})))) return node
  const next: any = configNode(doc, value)
  // Comments under an empty value stay when it gets its first settings.
  if (isScalar(node) && node.value === null && node.commentBefore) next.commentBefore = node.commentBefore
  return next
}

/** Reads the current config object of a component (or undefined). */
export function getComponentConfig(yamlText: string, section: SectionName, id: string): unknown {
  try {
    const doc: Doc = parseDocument(yamlText)
    const node = doc.getIn([section, id], true)
    return node?.toJSON?.() ?? undefined
  } catch {
    return undefined
  }
}

/** Removes a single reference from one pipeline's list; the definition and
 * other pipelines are untouched. */
export function removeFromPipeline(
  yamlText: string,
  pipelineId: string,
  role: 'receivers' | 'processors' | 'exporters',
  id: string,
): string {
  const doc: Doc = parseForEdit(yamlText)
  const seq = doc.getIn(['service', 'pipelines', pipelineId, role], true)
  if (seq instanceof YAMLSeq) {
    seq.items = seq.items.filter((it: any) => it?.value !== id)
  }
  return doc.toString(TO_STRING)
}

// The pipeline lists a component of each section can appear in. A receiver
// and an exporter may share an ID (otlp), so a reference is only one when
// it is in a list of its own section.
const PIPELINE_ROLES: Record<SectionName, string[]> = {
  receivers: ['receivers'],
  processors: ['processors'],
  exporters: ['exporters'],
  connectors: ['receivers', 'exporters'],
  extensions: [],
}

// Fields in component configurations that name an extension: auth, a
// persistent queue's storage, encoding extensions, observers and the like.
const EXTENSION_REF_KEYS = new Set([
  'authenticator',
  'additional_auth',
  'storage',
  'tail_storage',
  'encoding',
  'k8s_leader_elector',
  'watch_observers',
])

function forEachPipelineList(doc: Doc, section: SectionName, fn: (seq: YAMLSeq) => void) {
  const pipelines = doc.getIn(['service', 'pipelines'], true)
  if (!(pipelines instanceof YAMLMap)) return
  for (const pair of pipelines.items) {
    const pl = pair.value
    if (!(pl instanceof YAMLMap)) continue
    for (const role of PIPELINE_ROLES[section]) {
      const seq = pl.get(role, true)
      if (seq instanceof YAMLSeq) fn(seq)
    }
  }
}

// Calls fn for every scalar in the component configurations that names an
// extension by ID.
function forEachExtensionRef(doc: Doc, fn: (node: any) => void) {
  const walk = (node: unknown) => {
    if (node instanceof YAMLMap) {
      for (const pair of node.items as any[]) {
        const key = String(pair.key?.value ?? pair.key)
        const v = pair.value
        if (EXTENSION_REF_KEYS.has(key)) {
          if (v instanceof YAMLSeq) for (const it of v.items as any[]) fn(it)
          else if (v && typeof v === 'object' && 'value' in v) fn(v)
        }
        walk(v)
      }
    } else if (node instanceof YAMLSeq) {
      for (const it of node.items) walk(it)
    }
  }
  for (const section of ['receivers', 'processors', 'exporters', 'extensions', 'connectors']) {
    walk(doc.getIn([section], true))
  }
}

/** Removes a component definition and all references to it. */
export function removeComponent(yamlText: string, section: SectionName, id: string): string {
  const doc: Doc = parseForEdit(yamlText)
  doc.deleteIn([section, id])
  if (section === 'extensions') {
    const ext = doc.getIn(['service', 'extensions'], true)
    if (ext instanceof YAMLSeq) {
      ext.items = ext.items.filter((it: any) => it?.value !== id)
    }
  }
  forEachPipelineList(doc, section, (seq) => {
    seq.items = seq.items.filter((it: any) => it?.value !== id)
  })
  return doc.toString(TO_STRING)
}

/**
 * Renames a component ID everywhere: the definition key in its section and
 * every reference to it, which are the pipeline lists its section appears
 * in, and for an extension service.extensions and the fields of other
 * components that name it (auth, storage, encoding). Comments, quoting and
 * key order are kept. Used for the rename quick fix of upstream type
 * renames and to change a component's name.
 */
export function renameComponent(yamlText: string, section: SectionName, from: string, to: string): string {
  const doc: Doc = parseForEdit(yamlText)
  const sec = doc.getIn([section], true)
  if (sec instanceof YAMLMap) {
    for (const pair of sec.items) {
      const key = pair.key as any
      if (key?.value === from) key.value = to
    }
  }
  const rename = (node: any) => {
    if (node?.value === from) node.value = to
  }
  forEachPipelineList(doc, section, (seq) => seq.items.forEach(rename))
  if (section === 'extensions') {
    const ext = doc.getIn(['service', 'extensions'], true)
    if (ext instanceof YAMLSeq) ext.items.forEach(rename)
    forEachExtensionRef(doc, rename)
  }
  return doc.toString(TO_STRING)
}
