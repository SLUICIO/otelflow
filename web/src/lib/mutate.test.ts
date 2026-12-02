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

// The yaml package moves a comment that follows an empty value onto the
// value's line. An edit elsewhere must leave all of these as written.
describe('comments after an empty value', () => {
  const PIPELINES = 'service:\n  pipelines:\n    traces:\n      receivers: [otlp]\n      exporters: [debug]\n'
  const cases: Record<string, string> = {
    'above the next component': 'processors:\n  batch:\n  # Added by Sluicio\n  filter/a:\n    x: 1\n',
    'several lines': 'processors:\n  batch:\n  # one\n  # two\n  filter/a:\n',
    'after a blank line': 'processors:\n  batch:\n\n  # next\n  filter/a:\n',
    'on the same line': 'processors:\n  batch: # defaults\n  filter/a:\n',
    'on the same line and above the next': 'processors:\n  batch: # defaults\n  # next\n  filter/a:\n',
    'settings commented out': 'processors:\n  batch:\n    # timeout: 5s\n    #\n    # send_batch_size: 1\n  filter/a:\n',
    'commented out, with a blank line': 'processors:\n  batch:\n    # a\n\n    # b\n\n  # next\n  filter/a:\n',
    'same line and commented out': 'processors:\n  batch: # defaults\n    # timeout: 5s\n  # next\n  filter/a:\n',
    'last in its section': 'processors:\n  batch:\n  # last\n',
    'above the next section': 'processors:\n  batch:\n# next section\n',
    'nested': 'receivers:\n  otlp:\n    protocols:\n      grpc:\n      # over HTTP\n      http:\n    # end\n',
    'explicit nulls and empty maps': 'processors:\n  batch: null\n  # a\n  b: ~\n  # b\n  c: {}\n  # c\n  d:\n  # d\n  e: {x: 1}\n',
  }
  for (const [name, head] of Object.entries(cases)) {
    it(name, () => {
      const text = head + PIPELINES
      expect(renameComponent(text, 'exporters', 'absent', 'other')).toBe(text)
    })
  }

  it('stays below an anchored empty value', () => {
    // The package writes a space after the anchor.
    const text = 'processors:\n  batch: &b\n  # next\n  filter/a: *b\n'
    expect(renameComponent(text, 'exporters', 'absent', 'other').replace(/ +$/gm, '')).toBe(text)
  })

  it('stays when the text ends in an empty value', () => {
    for (const text of ['processors:\n  batch:', 'processors:\n  batch:\n  # end', 'processors:\n  batch:\n    # end']) {
      expect(renameComponent(text, 'exporters', 'absent', 'other').trimEnd()).toBe(text)
    }
  })

  it('stays when the component gets its first settings', () => {
    const text = 'processors:\n  batch: # tuned\n    # send_batch_size: 1\n  # next\n  filter/a:\n'
    expect(setComponentConfig(text, 'processors', 'batch', { timeout: '5s' })).toBe(
      'processors:\n  batch: # tuned\n    # send_batch_size: 1\n    timeout: 5s\n  # next\n  filter/a:\n',
    )
  })

  it('stays when the component is renamed, and the next one keeps its own when it is removed', () => {
    const text = 'processors:\n  batch:\n    # mine\n  # next\n  filter/a:\n'
    expect(renameComponent(text, 'processors', 'batch', 'batch/b')).toBe(text.replace('batch:', 'batch/b:'))
    expect(removeComponent(text, 'processors', 'batch')).toBe('processors:\n  # next\n  filter/a:\n')
  })
})
