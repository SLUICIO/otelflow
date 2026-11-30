import type { Diagnostic } from '../types'

/**
 * Messages from the #edit= editor to the page that embeds it. The parent
 * owns the configuration: it gets the full text after every change, so it
 * always holds what the user sees.
 *
 * The text can hold secrets the user typed, so messages only ever go to a
 * parent on this page's own origin (an app that serves OTelFlow under a
 * path of its own, such as /otelflow/). A cross-origin parent receives
 * nothing: postMessage drops a message whose targetOrigin does not match.
 */

export type ParentMessage =
  | { type: 'otelflow:ready'; version: string }
  | {
      type: 'otelflow:change'
      yaml: string
      /** True only once the validator has checked this text and found no errors. */
      valid: boolean
      /** True while this text is still being checked; valid, errors and warnings are then those of the previous text. */
      validating: boolean
      errors: number
      warnings: number
    }

export function changeMessage(
  yaml: string,
  state: 'pending' | 'valid' | 'invalid' | 'offline',
  diagnostics: Diagnostic[],
): ParentMessage {
  return {
    type: 'otelflow:change',
    yaml,
    valid: state === 'valid',
    validating: state === 'pending',
    errors: diagnostics.filter((d) => d.severity === 'error').length,
    warnings: diagnostics.filter((d) => d.severity === 'warning').length,
  }
}

/** Posts msg to the parent window, if there is one, on this origin only. */
export function postToParent(msg: ParentMessage, win: Window = window): boolean {
  if (win.parent === win) return false
  win.parent.postMessage(msg, win.location.origin)
  return true
}
