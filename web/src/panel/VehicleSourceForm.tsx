import { useEffect, useRef, useState } from 'react'
import { ChevronDown, CloudDownload, PlugZap, Save, Trash2 } from 'lucide-react'
import { t } from '../i18n'
import { AdminError, UnauthorizedError, type SavedVehicleSource, type VehicleSourceDraft, type VehicleSourceReport, type VehicleSourceStatus } from './adminApi'
import { useConfirm } from './Dialog'
import type { EditorProps } from './FeedEditors'
import { accessLost } from './useFleet'
import { useLeaveWarning } from './useLeaveWarning'
import { changeDraft, connectionLabel, sourceDraft, sourceProblem } from './vehicleSource'
import { TestReport } from './VehicleSourceStatus'

export type SourceProps = {
  currentSource: { sourceStatus?: VehicleSourceStatus } | null
  onSourceChange: () => void
  onDenied: (denied: boolean) => void
}
type ConnectionProps = Pick<EditorProps, 'api' | 'feedId' | 'onUnauthorized'> & SourceProps
type FormProps = Omit<ConnectionProps, 'currentSource' | 'onSourceChange'> & {
  stale?: boolean
  notice?: string | null
  saved: SavedVehicleSource | null
  onSaved: (next: SavedVehicleSource | null) => void
  onReload: () => void
}

function handleAccess(error: unknown, props: Pick<ConnectionProps, 'onUnauthorized' | 'onDenied'>) {
  if (!accessLost(error)) return false
  if (error instanceof UnauthorizedError) props.onUnauthorized()
  else props.onDenied(true)
  return true
}

export function VehicleSourceConnection({ currentSource, onSourceChange, ...props }: ConnectionProps) {
  const { feedId, api, onUnauthorized, onDenied } = props
  const [saved, setSaved] = useState<SavedVehicleSource | null>()
  const [failed, setFailed] = useState(false)
  const [reload, setReload] = useState(0)
  const [notice, setNotice] = useState<string | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    api.vehicleSource(feedId, controller.signal).then(result => {
      if (!controller.signal.aborted) setSaved(result.configured ? result : null)
    }, error => {
      if (!controller.signal.aborted && !handleAccess(error, { onUnauthorized, onDenied })) setFailed(true)
    })
    return () => controller.abort()
  }, [api, feedId, onUnauthorized, onDenied, reload])

  function retry() {
    setFailed(false)
    setSaved(undefined)
    setNotice(null)
    setReload(n => n + 1)
    onSourceChange()
  }
  function savedChanges(next: SavedVehicleSource | null) {
    setSaved(next)
    setNotice(next ? next.enabled ? t('Agency vehicle API saved') : t('Saved with polling disabled.') : t('Agency vehicle API removed'))
    if (saved?.enabled || next?.enabled) onSourceChange()
  }

  const status = currentSource?.sourceStatus
  const stale = !!currentSource && status?.revision !== (saved?.enabled ? saved.revision : undefined)
  const state = status?.state ?? saved?.sourceStatus?.state
  const label = failed ? t('Settings unavailable') : saved === undefined ? t('Loading…')
    : stale ? t('Settings changed') : !saved ? t('Not configured') : !saved.enabled ? t('Disabled') : connectionLabel(state ?? 'waiting')
  return <details className="vehicle-source">
    <summary>
      <CloudDownload size={18} aria-hidden="true" />
      <span>{t('Agency vehicle API')}<small>{label}</small></span>
      <ChevronDown size={17} aria-hidden="true" />
    </summary>
    {failed ? <div className="connection-body">
      <p className="form-error" role="alert">{t('Could not load the vehicle API settings.')}</p>
      <button type="button" className="secondary" onClick={retry}>{t('Try again')}</button>
    </div> : saved !== undefined && <VehicleSourceForm {...props} stale={stale} notice={notice}
      key={saved?.revision ?? 'new'} saved={saved} onReload={retry} onSaved={savedChanges} />}
  </details>
}

export function VehicleSourceForm(props: FormProps) {
  const { api, feedId, saved, onSaved, onReload } = props
  const [draft, setDraft] = useState(() => sourceDraft(saved))
  const [busy, setBusy] = useState<'test' | 'save' | 'delete' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [rejected, setRejected] = useState(false)
  const conflict = props.stale || rejected
  const [report, setReport] = useState<VehicleSourceReport | null>(null)
  const request = useRef<AbortController | null>(null)
  const { confirm, dialog } = useConfirm()
  const initial = sourceDraft(saved)
  const dirty = draft.enabled !== initial.enabled || draft.url !== initial.url || draft.authKind !== initial.authKind ||
    draft.intervalSeconds !== initial.intervalSeconds || !!draft.secret
  const retained = saved?.hasSecret && saved.url === draft.url && saved.authKind === draft.authKind
  useLeaveWarning(dirty)
  useEffect(() => () => request.current?.abort(), [])
  useEffect(() => {
    if (props.stale && busy === 'test') request.current?.abort()
  }, [props.stale, busy])

  function edit(change: Partial<VehicleSourceDraft>) {
    setDraft(current => changeDraft(current, change))
    setReport(null)
    if (!conflict) setError(null)
  }

  async function run(action: 'test' | 'save' | 'delete') {
    if (request.current || conflict) return
    const effect = t('The panel will use the GPS bridge. Public GPS and GTFS-RT feeds stay unchanged.')
    if (action === 'delete' && !await confirm({
      title: t('Delete the vehicle API connection?'), body: t('This removes the saved settings and access key.') + ' ' + effect,
      action: t('Delete connection'), danger: true,
    })) return
    if (action === 'save' && saved?.enabled && !draft.enabled && !await confirm({
      title: t('Disable the vehicle API?'), body: effect, action: t('Disable connection'),
    })) return
    const controller = new AbortController()
    request.current = controller
    setBusy(action)
    setError(null)
    setReport(null)
    try {
      if (action === 'test') {
        const result = await api.testVehicleSource(feedId, draft, controller.signal)
        if (!controller.signal.aborted) setReport(result)
      } else if (action === 'save') {
        const next = await api.saveVehicleSource(feedId, draft)
        if (!controller.signal.aborted) onSaved(next)
      } else if (saved) {
        await api.deleteVehicleSource(feedId, saved.revision)
        if (!controller.signal.aborted) onSaved(null)
      }
    } catch (failure) {
      if (controller.signal.aborted || handleAccess(failure, props)) return
      if (failure instanceof AdminError) {
        setRejected(failure.status === 409)
        const counts = failure.report?.stats
        const skipped = failure.errorCode === 'noCurrentPositions' && counts
          ? ' ' + t('Skipped {stale} stale and {future} future positions.', counts) : ''
        setError(failure.errorCode ? sourceProblem(failure.errorCode) + skipped : failure.message)
      } else setError(t('The action could not be completed. Try again.'))
    } finally {
      request.current = null
      setBusy(null)
    }
  }

  return <form className="connection-body source-form" autoComplete="off" onSubmit={event => {
    event.preventDefault()
    if (dirty) void run('save')
  }}>
    {dialog}
    {props.notice && !dirty && !conflict && !busy && !report && !error && <p className="source-saved form-ok" role="status">{props.notice}</p>}
    <p>{t('Only this panel uses the agency API. Public GPS and GTFS-RT feeds stay unchanged.')}</p>
    <fieldset disabled={!!busy || conflict}>
      <label className="field">
        <span>{t('Vehicle API address')}</span>
        <input required type="url" maxLength={2000} placeholder="https://api.example.org/vehicles" value={draft.url}
          autoCapitalize="none" spellCheck={false} onChange={e => edit({ url: e.target.value })} aria-describedby="vehicle-url-help" />
      </label>
      <p id="vehicle-url-help">{t('Use a public HTTPS URL without keys or query parameters.')}</p>
      <div className="source-options">
        <label className="field">
          <span>{t('Authentication')}</span>
          <select value={draft.authKind} onChange={e => edit({ authKind: e.target.value as VehicleSourceDraft['authKind'] })}>
            <option value="none">{t('No authentication')}</option>
            <option value="bearer">Bearer</option>
            <option value="apiKey">X-API-Key</option>
          </select>
        </label>
        <label className="field">
          <span>{t('Poll interval')}</span>
          <select value={draft.intervalSeconds} onChange={e => edit({ intervalSeconds: Number(e.target.value) as VehicleSourceDraft['intervalSeconds'] })}>
            {[15, 30, 60].map(n => <option key={n} value={n}>{t('{n} seconds', { n })}</option>)}
          </select>
        </label>
      </div>
      {draft.authKind === 'none' && saved?.hasSecret && <p className="check-warning" role="status">
        {t('Saving without authentication removes the saved access key.')}
      </p>}
      {draft.authKind !== 'none' && <label className="field">
        <span>{retained ? t('New access key') : t('Access key')} {retained && <span className="badge badge-ok">{t('Saved')}</span>}</span>
        <input type="password" autoComplete="new-password" maxLength={8192} required={!retained} spellCheck={false}
          placeholder={retained ? t('Leave blank to keep the key') : undefined} value={draft.secret ?? ''} onChange={e => edit({ secret: e.target.value })} />
      </label>}
      <button type="button" className="secondary" onClick={e => {
        if (e.currentTarget.form?.reportValidity()) void run('test')
      }}><PlugZap size={16} aria-hidden="true" />{busy === 'test' ? t('Testing…') : t('Test connection')}</button>
      {report && !conflict && <TestReport report={report} />}
      <label className="source-enable">
        <input type="checkbox" checked={draft.enabled} onChange={e => edit({ enabled: e.target.checked })} />
        {t('Use this API for fleet tracking')}
      </label>
      <p>{draft.enabled ? t('Saving starts polling and replaces the GPS list in the panel.') : t('With polling off, the panel shows the GPS bridge.')}</p>
    </fieldset>
    {props.stale && <p role="alert" className="form-error">{t('Settings changed. Reload to discard this draft and see the current connection.')}</p>}
    {error && !props.stale && <p role="alert" className="form-error">{error}</p>}
    {conflict ? <button className="secondary" type="button" onClick={onReload}>{t('Reload settings')}</button> :
      <div className="source-actions">
        <button type="submit" className="primary" disabled={!!busy || !dirty}><Save size={16} aria-hidden="true" />
          {busy === 'save' ? t('Saving…') : draft.enabled && !saved?.enabled ? t('Save and enable') : t('Save')}
        </button>
        {saved && <button type="button" className="ghost danger" disabled={!!busy} onClick={() => void run('delete')}>
          <Trash2 size={16} aria-hidden="true" />{t('Delete connection')}
        </button>}
      </div>}
  </form>
}
