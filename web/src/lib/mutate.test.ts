import { describe, expect, it } from 'vitest'
import { parse } from 'yaml'
import { addComponent, getComponentConfig, removeComponent, renameComponent, setComponentConfig } from './mutate'

// Sluicio masks a secret as the string '********' and restores it from the
// stored value when the configuration comes back, so every edit has to
// leave a masked value exactly as it was written.
const MASKED = `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  # Sluicio ingest
  otlp_http/sluicio:
    endpoint: https://ingest.sluicio.com
    headers:
      Authorization: "********" # restored on send
    compression: gzip
  kafka:
    brokers: [localhost:9092]
    auth:
      sasl:
        username: u
        password: '********'
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http/sluicio, kafka]
`

describe('setComponentConfig', () => {
  it('keeps masked values, their quoting and comments when another field changes', () => {
    const cfg = getComponentConfig(MASKED, 'exporters', 'otlp_http/sluicio') as Record<string, unknown>
    expect(cfg.headers).toEqual({ Authorization: '********' })
    const out = setComponentConfig(MASKED, 'exporters', 'otlp_http/sluicio', { ...cfg, compression: 'zstd' })
    expect(out).toContain('Authorization: "********" # restored on send')
    expect(out).toContain('# Sluicio ingest')
    expect(out).toContain('compression: zstd')
    expect(parse(out).exporters['otlp_http/sluicio'].headers.Authorization).toBe('********')
    // Nothing else moved.
    expect(out.replace('compression: zstd', 'compression: gzip')).toBe(MASKED)
  })

  it('keeps a masked value nested in a block whose sibling changes', () => {
    const cfg = getComponentConfig(MASKED, 'exporters', 'kafka') as any
    cfg.auth.sasl.username = 'v'
    const out = setComponentConfig(MASKED, 'exporters', 'kafka', cfg)
    expect(out).toContain("password: '********'")
    expect(parse(out).exporters.kafka.auth.sasl).toEqual({ username: 'v', password: '********' })
  })

  it('leaves the text unchanged when nothing changed', () => {
    for (const id of ['otlp_http/sluicio', 'kafka']) {
      const cfg = getComponentConfig(MASKED, 'exporters', id)
      expect(setComponentConfig(MASKED, 'exporters', id, cfg)).toBe(MASKED)
    }
  })

  it('removes a field the form cleared and adds a new one', () => {
    const cfg = getComponentConfig(MASKED, 'exporters', 'otlp_http/sluicio') as Record<string, unknown>
    delete cfg.compression
    const out = setComponentConfig(MASKED, 'exporters', 'otlp_http/sluicio', { ...cfg, timeout: '10s' })
    const parsed = parse(out).exporters['otlp_http/sluicio']
    expect(parsed).toEqual({ endpoint: 'https://ingest.sluicio.com', headers: { Authorization: '********' }, timeout: '10s' })
  })

  it('writes a masked value it creates as a string', () => {
    const out = setComponentConfig(MASKED, 'exporters', 'kafka', { brokers: ['localhost:9092'], password: '********' })
    expect(parse(out).exporters.kafka.password).toBe('********')
  })
})

describe('other edits', () => {
  it('leave masked values exactly as written', () => {
    const edits = [
      addComponent(MASKED, 'exporter', 'debug', {}, { pipelines: ['traces'] }),
      removeComponent(MASKED, 'receivers', 'otlp'),
      renameComponent(MASKED, 'exporters', 'kafka', 'kafka/primary'),
    ]
    for (const out of edits) {
      expect(out).toContain('Authorization: "********" # restored on send')
      expect(out).toContain("password: '********'")
    }
  })
})

describe('renameComponent', () => {
  const CONFIG = `receivers:
  otlp:
    protocols:
      grpc:
processors:
  # Added by Sluicio
  filter/sluicio-trim:
    error_mode: ignore
extensions:
  file_storage/queue:
    directory: /var/lib/otelcol
exporters:
  otlp:
    endpoint: backend:4317
    sending_queue:
      storage: file_storage/queue
service:
  extensions: [file_storage/queue]
  pipelines:
    traces:
      receivers: [otlp]
      processors: [filter/sluicio-trim] # trims spans
      exporters: [otlp]
    logs:
      receivers: [otlp]
      processors: [filter/sluicio-trim]
      exporters: [otlp]
`

  it('renames the definition and every pipeline reference, keeping comments', () => {
    const out = renameComponent(CONFIG, 'processors', 'filter/sluicio-trim', 'filter/drop-noise')
    expect(out).toBe(CONFIG.replaceAll('filter/sluicio-trim', 'filter/drop-noise'))
  })

  it('gives a plain type a name, and takes it away', () => {
    const named = renameComponent(CONFIG, 'exporters', 'otlp', 'otlp/backend')
    const parsed = parse(named)
    expect(Object.keys(parsed.exporters)).toEqual(['otlp/backend'])
    expect(parsed.service.pipelines.traces.exporters).toEqual(['otlp/backend'])
    expect(renameComponent(named, 'exporters', 'otlp/backend', 'otlp')).toBe(CONFIG)
  })

  it('leaves a receiver with the same ID as the renamed exporter alone', () => {
    const parsed = parse(renameComponent(CONFIG, 'exporters', 'otlp', 'otlp_grpc'))
    expect(Object.keys(parsed.receivers)).toEqual(['otlp'])
    expect(parsed.service.pipelines.traces.receivers).toEqual(['otlp'])
    expect(parsed.service.pipelines.traces.exporters).toEqual(['otlp_grpc'])
  })

  it('renames an extension where it is enabled and where components use it', () => {
    const parsed = parse(renameComponent(CONFIG, 'extensions', 'file_storage/queue', 'file_storage/persist'))
    expect(parsed.service.extensions).toEqual(['file_storage/persist'])
    expect(parsed.exporters.otlp.sending_queue.storage).toBe('file_storage/persist')
  })
})

describe('removeComponent', () => {
  it('removes only references from the lists of its own section', () => {
    const cfg = `receivers:
  otlp:
exporters:
  otlp:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp]
`
    const parsed = parse(removeComponent(cfg, 'exporters', 'otlp'))
    expect(parsed.exporters).toEqual({})
    expect(parsed.service.pipelines.traces.receivers).toEqual(['otlp'])
    expect(parsed.service.pipelines.traces.exporters).toEqual([])
  })
})
