import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Diagnostic } from '../types'
import { changeMessage, postToParent } from './parent'
import { decodeShare, encodeShare, parseShareHash } from './share'

function fakeWindow(framed: boolean) {
  const parent = { postMessage: vi.fn() }
  const win = { location: { origin: 'https://app.sluicio.com' }, parent, postMessage: vi.fn() }
  if (!framed) (win as { parent: unknown }).parent = win
  return { win: win as unknown as Window, parent, self: win }
}

describe('postToParent', () => {
  it('posts to a framing parent on this origin only', () => {
    const { win, parent } = fakeWindow(true)
    expect(postToParent({ type: 'otelflow:ready', version: '0.166.0' }, win)).toBe(true)
    expect(parent.postMessage).toHaveBeenCalledWith({ type: 'otelflow:ready', version: '0.166.0' }, 'https://app.sluicio.com')
  })

  it('posts nothing when the page is not framed', () => {
    const { win, self } = fakeWindow(false)
    expect(postToParent({ type: 'otelflow:ready', version: '0.166.0' }, win)).toBe(false)
    expect(self.postMessage).not.toHaveBeenCalled()
  })
})

describe('changeMessage', () => {
  const diags: Diagnostic[] = [
    { severity: 'error', message: 'e' },
    { severity: 'warning', message: 'w1' },
    { severity: 'warning', message: 'w2' },
    { severity: 'info', message: 'i' },
  ]

  it('carries the full text and the validation state', () => {
    expect(changeMessage('a: 1\n', 'invalid', diags)).toEqual({
      type: 'otelflow:change',
      yaml: 'a: 1\n',
      valid: false,
      validating: false,
      errors: 1,
      warnings: 2,
    })
    expect(changeMessage('a: 1\n', 'valid', [])).toMatchObject({ valid: true, validating: false, errors: 0 })
  })

  it('is never valid while the text is still being checked', () => {
    expect(changeMessage('a: 1\n', 'pending', [])).toMatchObject({ valid: false, validating: true })
    expect(changeMessage('a: 1\n', 'offline', [])).toMatchObject({ valid: false, validating: false })
  })
})

describe('#edit= fragment', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('parses with its theme and round-trips the payload', async () => {
    const payload = await encodeShare({ yaml: 'receivers:\n  otlp:\n', version: '0.166.0' })
    vi.stubGlobal('window', { location: { hash: `#edit=${payload}&theme=dark` } })
    const h = parseShareHash()
    expect(h).toMatchObject({ mode: 'edit', payload, theme: 'dark' })
    expect(await decodeShare(h!.payload)).toEqual({ yaml: 'receivers:\n  otlp:\n', version: '0.166.0', effective: false })
  })
})
