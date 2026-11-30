import { parseDocument, YAMLMap, YAMLSeq } from 'yaml'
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
  const doc: Doc = parseDocument(yamlText)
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
  const doc: Doc = parseDocument(yamlText)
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
  const doc: Doc = parseDocument(yamlText)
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
  return configNode(doc, value)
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
  const doc: Doc = parseDocument(yamlText)
  const seq = doc.getIn(['service', 'pipelines', pipelineId, role], true)
  if (seq instanceof YAMLSeq) {
    seq.items = seq.items.filter((it: any) => it?.value !== id)
  }
  return doc.toString(TO_STRING)
}

/** Removes a component definition and all references to it. */
export function removeComponent(yamlText: string, section: SectionName, id: string): string {
  const doc: Doc = parseDocument(yamlText)
  doc.deleteIn([section, id])
  // Drop from service.extensions
  const ext = doc.getIn(['service', 'extensions'], true)
  if (ext instanceof YAMLSeq) {
    ext.items = ext.items.filter((it: any) => it?.value !== id)
  }
  // Drop from every pipeline list
  const pipelines = doc.getIn(['service', 'pipelines'], true)
  if (pipelines instanceof YAMLMap) {
    for (const pair of pipelines.items) {
      const pl = pair.value
      if (!(pl instanceof YAMLMap)) continue
      for (const role of ['receivers', 'processors', 'exporters']) {
        const seq = pl.get(role, true)
        if (seq instanceof YAMLSeq) {
          seq.items = seq.items.filter((it: any) => it?.value !== id)
        }
      }
    }
  }
  return doc.toString(TO_STRING)
}

/**
 * Renames a component ID everywhere: the definition key in its section plus
 * every pipeline reference (and service.extensions for extensions). Used by
 * the rename quick fix for upstream type renames; comment-preserving.
 */
export function renameComponent(yamlText: string, section: SectionName, from: string, to: string): string {
  const doc = parseDocument(yamlText)
  const sec = doc.getIn([section], true)
  if (sec instanceof YAMLMap) {
    for (const pair of sec.items) {
      const key = pair.key as any
      if (key?.value === from) key.value = to
    }
  }
  const renameIn = (seq: unknown) => {
    if (seq instanceof YAMLSeq) {
      for (const it of seq.items as any[]) {
        if (it?.value === from) it.value = to
      }
    }
  }
  renameIn(doc.getIn(['service', 'extensions'], true))
  const pipelines = doc.getIn(['service', 'pipelines'], true)
  if (pipelines instanceof YAMLMap) {
    for (const pair of pipelines.items) {
      const pl = pair.value
      if (!(pl instanceof YAMLMap)) continue
      for (const role of ['receivers', 'processors', 'exporters']) {
        renameIn(pl.get(role, true))
      }
    }
  }
  return doc.toString(TO_STRING)
}
