export type Kind = 'receiver' | 'processor' | 'exporter' | 'extension' | 'connector'
export type Signal = 'traces' | 'metrics' | 'logs'

export interface SchemaNode {
  type?: 'object' | 'map' | 'array' | 'string' | 'int' | 'number' | 'bool' | 'duration'
  properties?: Record<string, SchemaNode>
  items?: SchemaNode
  values?: SchemaNode
  enum?: string[]
  required?: string[]
  default?: unknown
  description?: string
  examples?: unknown[]
  secret?: boolean
  additionalProperties?: boolean
  /** Collector versions the field (or an anyOf form) exists in. */
  added?: string
  removed?: string
  /** Other shapes the collector also accepts, e.g. headers as a list. */
  anyOf?: SchemaNode[]
  /** The enum matches in any case. */
  caseInsensitive?: boolean
  maxProperties?: number
  /** Left out of the effective configuration a collector reports. */
  omittedFromEffective?: boolean
}

export interface Connection {
  from: Signal
  to: Signal
}

export interface Component {
  type: string
  kind: Kind
  signals?: Signal[]
  connects?: Connection[]
  added: string
  deprecated?: string
  removed?: string
  renamedTo?: string
  renamedIn?: string
  stability: string
  distributions?: string[]
  docsUrl?: string
  description: string
  schema?: SchemaNode
  available: boolean
  isDeprecated: boolean
}

/** Machine-applicable remedy attached to a diagnostic (currently renames). */
export interface DiagnosticFix {
  type: 'rename'
  section: SectionName
  from: string
  to: string
}

export interface Diagnostic {
  severity: 'error' | 'warning' | 'info'
  message: string
  path?: string
  line?: number
  column?: number
  hint?: string
  fix?: DiagnosticFix
}

export interface ValidationResult {
  valid: boolean
  diagnostics: Diagnostic[]
}

export interface Meta {
  versions: string[]
  defaultVersion: string
  distributions: string[]
}

/** Parsed view of the config used to draw the flow graph. */
/** Summary of service::telemetry — the collector's own telemetry. */
export interface TelemetryModel {
  logs?: string
  metrics?: string
  traces?: string
}

export interface ConfigModel {
  sections: Record<SectionName, string[]>
  pipelines: PipelineModel[]
  serviceExtensions: string[]
  telemetry?: TelemetryModel
  parseError?: string
}

export type SectionName = 'receivers' | 'processors' | 'exporters' | 'extensions' | 'connectors'

export interface PipelineModel {
  id: string
  signal: Signal | 'unknown'
  receivers: string[]
  processors: string[]
  exporters: string[]
}

export const KIND_TO_SECTION: Record<Kind, SectionName> = {
  receiver: 'receivers',
  processor: 'processors',
  exporter: 'exporters',
  extension: 'extensions',
  connector: 'connectors',
}

export const SECTION_TO_KIND: Record<SectionName, Kind> = {
  receivers: 'receiver',
  processors: 'processor',
  exporters: 'exporter',
  extensions: 'extension',
  connectors: 'connector',
}

export function componentType(id: string): string {
  const i = id.indexOf('/')
  return i >= 0 ? id.slice(0, i) : id
}
