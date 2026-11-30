import { useState } from 'react'
import { instanceName, nameError, withName } from '../lib/componentId'
import type { Component, Kind } from '../types'
import { componentType } from '../types'
import { SchemaForm } from './SchemaForm'

interface Props {
  kind: Kind
  id: string
  /** Pipeline the node was clicked in; scopes what Remove does. */
  pipeline?: string
  component: Component | undefined
  initialConfig: unknown
  /** IDs of the other components in the same section, which a new name may not take. */
  takenIds: string[]
  /** id is the component's new ID when its name changed. */
  onApply: (config: unknown, id: string) => void
  onRemove: () => void
  onClose: () => void
}

/**
 * Detail/edit dialog for an existing component. Same modal presentation as
 * the add-component dialog so both node interactions behave alike.
 */
export function DetailsDialog({ kind, id, pipeline, component, initialConfig, takenIds, onApply, onRemove, onClose }: Props) {
  const [config, setConfig] = useState<Record<string, unknown>>(
    initialConfig && typeof initialConfig === 'object' && !Array.isArray(initialConfig)
      ? (initialConfig as Record<string, unknown>)
      : {},
  )
  const [dirty, setDirty] = useState(false)
  const type = componentType(id)
  const [name, setName] = useState(instanceName(id))
  const newId = withName(type, name)
  const renamed = newId !== id
  const nameErr = renamed ? nameError(type, name, takenIds) : null

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal modal--sm" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <h2 className="mono">{id}</h2>
          <span className="pill pill--outline">{kind}</span>
          <div style={{ flex: 1 }} />
          <button className="btn btn--link" onClick={onClose} aria-label="Close">✕</button>
        </div>
        <div className="modal-body">
          <div className="form-field" style={{ marginBottom: 14 }}>
            <label className="form-label" htmlFor="component-name">
              <span>Name</span>
              <span className="muted small">optional; tells components of one type apart</span>
            </label>
            <div className="name-input">
              <span className="mono muted">{type}/</span>
              <input
                id="component-name"
                className="text-input mono"
                type="text"
                value={name}
                spellCheck={false}
                autoComplete="off"
                placeholder="no name"
                aria-invalid={nameErr ? true : undefined}
                aria-describedby="component-name-desc"
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div id="component-name-desc" className="form-desc" style={nameErr ? { color: 'var(--err)' } : undefined}>
              {nameErr ?? (renamed ? `Renames '${id}' to '${newId}' here and wherever it is used.` : `Pipelines and other references follow a rename.`)}
            </div>
          </div>
          {component ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
              <p className="dialog-desc">{component.description}</p>
              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {kind === 'connector'
                  ? (component.connects ?? []).map((cn, i) => (
                      <span key={i} className="pill pill--info">{cn.from} → {cn.to}</span>
                    ))
                  : (component.signals ?? []).map((s) => (
                      <span key={s} className={`pill pill--${s}`}>{s}</span>
                    ))}
                <span className="pill pill--outline">since v{component.added}</span>
                <span className="pill pill--outline">{component.stability}</span>
                {component.isDeprecated && (
                  <span className="pill pill--warn">
                    deprecated since v{component.deprecated}
                    {component.renamedTo && `, renamed to ${component.renamedTo}`}
                  </span>
                )}
                {!component.available && (
                  <span className="pill pill--err">
                    {component.removed ? `removed in v${component.removed}` : `added in v${component.added}`}
                  </span>
                )}
                {component.docsUrl && (
                  <a
                    className="docs-link"
                    href={component.docsUrl}
                    target="_blank"
                    rel="noreferrer"
                  >
                    Documentation ↗
                  </a>
                )}
              </div>
              <fieldset className="form-fieldset">
                <legend>Configuration</legend>
                <SchemaForm
                  schema={component.schema ?? {}}
                  value={config}
                  onChange={(v) => {
                    setConfig(v)
                    setDirty(true)
                  }}
                />
              </fieldset>
            </div>
          ) : (
            <p className="dialog-desc">
              Unknown component type — not in the curated registry for this collector version. You can
              still edit its configuration directly in the YAML editor.
            </p>
          )}
        </div>
        <div className="modal-footer" style={{ justifyContent: 'space-between' }}>
          <button className="btn btn--danger" onClick={onRemove} title={pipeline ? `Removes '${id}' from pipeline '${pipeline}' only` : undefined}>
            {pipeline ? `Remove from ${pipeline}` : 'Remove'}
          </button>
          <div style={{ display: 'flex', gap: 10 }}>
            <button className="btn" onClick={onClose}>Cancel</button>
            {(component || renamed) && (
              <button
                className="btn btn--primary"
                disabled={(!dirty && !renamed) || !!nameErr}
                onClick={() => {
                  onApply(config, newId)
                  onClose()
                }}
              >
                Apply changes
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
