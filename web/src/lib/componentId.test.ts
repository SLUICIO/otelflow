import { describe, expect, it } from 'vitest'
import { instanceName, nameError, withName } from './componentId'

describe('component IDs', () => {
  it('split and join the instance name', () => {
    expect(instanceName('filter/sluicio-trim')).toBe('sluicio-trim')
    expect(instanceName('filter/a/b')).toBe('a/b')
    expect(instanceName('filter')).toBe('')
    expect(withName('filter', 'drop-noise')).toBe('filter/drop-noise')
    expect(withName('filter', '')).toBe('filter')
  })

  // The same names otelcol-contrib 0.166.0 accepts and rejects (see
  // TestComponentIDs in internal/validate).
  it('accept what the collector accepts', () => {
    for (const name of ['drop-noise', 'a.b_c/d', 'ünïcode', '(x)', 'a:b', 'a@b', 'a#b', '']) {
      expect(nameError('transform', name, []), name).toBeNull()
    }
  })

  it('refuse what the collector refuses', () => {
    expect(nameError('transform', 'a b', [])).toBe('The name may not hold spaces.')
    for (const name of ['a+b', 'a$b', 'a|b', 'a~b', 'a<b', 'a\u0007b']) {
      expect(nameError('transform', name, []), name).toMatch(/control characters or symbols/)
    }
    expect(nameError('transform', 'x'.repeat(1025), [])).toBe('The name is longer than 1024 bytes.')
  })

  it('refuse a name another component of the section has', () => {
    expect(nameError('filter', 'drop-noise', ['filter/drop-noise', 'batch'])).toBe(
      "Another component is already named 'filter/drop-noise'.",
    )
    expect(nameError('filter', '', ['filter'])).toBe("Another component is already named 'filter'.")
    expect(nameError('filter', 'other', ['filter/drop-noise'])).toBeNull()
  })
})
