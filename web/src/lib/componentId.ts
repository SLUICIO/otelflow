/**
 * Component IDs as the collector parses them (component.ID): type or
 * type/name. The name is 1 to 1024 bytes with no whitespace, control
 * characters or symbols; letters in any script, digits and punctuation such
 * as - _ . / : @ are fine.
 */

const NAME_RE = /^[^\p{Z}\p{C}\p{S}]+$/u

/** The instance name of an ID: filter/drop-noise → drop-noise, filter → "". */
export function instanceName(id: string): string {
  const i = id.indexOf('/')
  return i < 0 ? '' : id.slice(i + 1)
}

/** The ID for a type and an instance name ("" for none). */
export function withName(type: string, name: string): string {
  return name === '' ? type : `${type}/${name}`
}

/**
 * Why a new instance name cannot be used, or null. taken holds the IDs of
 * the other components in the same section.
 */
export function nameError(type: string, name: string, taken: string[]): string | null {
  if (name !== '') {
    if (new TextEncoder().encode(name).length > 1024) return 'The name is longer than 1024 bytes.'
    if (!NAME_RE.test(name)) {
      return /\s/u.test(name)
        ? 'The name may not hold spaces.'
        : 'The name may not hold control characters or symbols such as + $ = < > | ~ ^ `.'
    }
  }
  const id = withName(type, name)
  if (taken.includes(id)) return `Another component is already named '${id}'.`
  return null
}
