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
