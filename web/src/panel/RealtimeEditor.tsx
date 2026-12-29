import { useEffect, useState } from 'react'
import { BusFront, ChevronDown, ChevronUp, CircleCheck, CircleHelp, CircleOff, CirclePause, Radio, RefreshCw } from 'lucide-react'
import { locale, t } from '../i18n'
import { AdminError, UnauthorizedError, type AdminFleetSnapshot, type AdminRealtimeState, type AdminRoute, type VehicleSourceStatus } from './adminApi'
import type { EditorProps } from './FeedEditors'
import { PassengerAlerts } from './PassengerAlerts'
import { SourceHealth } from './VehicleSourceStatus'
import { LiveConnections } from './LiveConnections'
import { FleetTracker } from './FleetTracker'
import { countMatches, isActive, matchLabel, positionAgeMs } from './fleet'
import { accessLost, useFleet } from './useFleet'

type SummaryProps = {
  active: number
  matched: number
  uncertain?: number
  unmatched?: number
  offDuty?: number
  source?: AdminFleetSnapshot['source']
  status?: VehicleSourceStatus
}

// GPS answers count only matched vehicles. The rest have no trip.
export function FleetSummary({ active, matched, uncertain = 0, unmatched = active - matched, offDuty = 0, source, status }: SummaryProps) {
  const percent = active ? matched / active : null
  return (
    <section className="record-card fleet-summary">
      <div className="live-heading">
        <h3><Radio size={19} aria-hidden="true" />{t('Fleet overview')}</h3>
        <span className="muted">{source === 'agencyApi' ? t('Agency vehicle API') : t('Vehicle GPS bridge')} · {t('Last 5 minutes')}</span>
      </div>
      {status && <SourceHealth status={status} active={active} />}
      <dl className={source === 'agencyApi' ? 'overview-metrics fleet-decisions' : 'overview-metrics'}>
        <div><dt><BusFront size={16} aria-hidden="true" />{t('Active vehicles')}</dt><dd>{active.toLocaleString(locale())}</dd></div>
        <div><dt><CircleCheck size={16} aria-hidden="true" />{t('Matched to trips')}</dt><dd>{matched.toLocaleString(locale())}</dd></div>
        {source === 'agencyApi' && <div><dt><CircleHelp size={16} aria-hidden="true" />{matchLabel('uncertain')}</dt><dd>{uncertain.toLocaleString(locale())}</dd></div>}
        <div><dt><CircleOff size={16} aria-hidden="true" />{matchLabel('unmatched')}</dt><dd className={unmatched ? 'check-warning' : undefined}>{unmatched.toLocaleString(locale())}</dd></div>
        {source === 'agencyApi' && <div><dt><CirclePause size={16} aria-hidden="true" />{matchLabel('offDuty')}</dt><dd>{offDuty.toLocaleString(locale())}</dd></div>}
      </dl>
      <div className="fleet-caption">
        {percent === null ? <>
          <p>{status?.state === 'waiting' ? t('Waiting for the first vehicle update.') : t('No vehicle positions received in the last 5 minutes.')}</p>
          <strong>—</strong>
        </> : <>
          <span>{t('Matched share of all active vehicles')}</span>
          <div className="fleet-meter" aria-hidden="true"><div style={{ width: `${percent * 100}%` }} /></div>
          <strong>{percent.toLocaleString(locale(), { style: 'percent', maximumFractionDigits: 1 })}</strong>
        </>}
      </div>
    </section>
  )
}

function LiveFleet({ snapshot, receivedAt }: { snapshot: AdminFleetSnapshot; receivedAt: number }) {
  const [now, setNow] = useState(receivedAt)
  useEffect(() => {
    const tick = () => { if (!document.hidden) setNow(performance.now()) }
    const timer = window.setInterval(tick, 1000)
    document.addEventListener('visibilitychange', tick)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
    }
  }, [])
  const elapsedMs = Math.max(0, now - receivedAt)
  const vehicles = snapshot.vehicles.filter(v => isActive(positionAgeMs(v.recordedAt, snapshot.asOf, elapsedMs)))
  return <>
    <FleetSummary active={vehicles.length} {...countMatches(vehicles)} source={snapshot.source} status={snapshot.sourceStatus} />
    <FleetTracker source={snapshot.source} vehicles={vehicles} asOf={snapshot.asOf} elapsedMs={elapsedMs} />
  </>
}

export function RealtimeEditor({ initialUrl, ...props }: EditorProps & { initialUrl: string | null }) {
  const { api, feedId, onUnauthorized } = props
  const [state, setState] = useState<AdminRealtimeState | null>(null)
  const [updated, setUpdated] = useState<Date | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [routes, setRoutes] = useState<AdminRoute[] | null>(null)
  const [routeError, setRouteError] = useState(false)
  const [revision, setRevision] = useState(0)
  const [refreshing, setRefreshing] = useState(false)
  const [tracking, setTracking] = useState(false)
  const [denied, setDenied] = useState(false)
  const [sourceVersion, setSourceVersion] = useState(0)
  const fleet = useFleet(api, feedId, tracking && !denied, onUnauthorized, sourceVersion)
  const refresh = () => {
    setRefreshing(true)
    setRevision(n => n + 1)
  }
  function sourceChanged() {
    // Keep the alert editor mounted, but retire every read started before this save.
    setUpdated(null)
    setSourceVersion(version => version + 1)
    refresh()
  }
  function toggleFleet() {
    if (tracking && fleet.error === 'denied') {
      // Keep cached counts hidden until the summary endpoint confirms access again.
      setDenied(true)
      refresh()
    }
    if (tracking && fleet.snapshot && fleet.snapshot.sourceStatus?.revision !== state?.sourceStatus?.revision) {
      setUpdated(null)
      refresh()
    }
    setTracking(!tracking)
  }

  useEffect(() => {
    if (routes) return
    let current = true
    api.routes(feedId).then(loaded => {
      if (!current) return
      setRoutes(loaded)
      setRouteError(false)
    }, failure => {
      if (!current) return
      if (failure instanceof UnauthorizedError) onUnauthorized()
      else if (accessLost(failure)) setDenied(true)
      else setRouteError(true)
    })
    return () => { current = false }
  }, [api, feedId, routes, revision, onUnauthorized])

  useEffect(() => {
    let current = true
    const controller = new AbortController()
    let pending = false
    async function load() {
      if (pending || document.hidden) return
      pending = true
      try {
        const next = await api.serviceAlerts(feedId, controller.signal)
        if (!current) return
        setState(next)
        setUpdated(new Date())
        setDenied(false)
        setError(null)
      } catch (failure) {
        if (!current) return
        if (failure instanceof UnauthorizedError) onUnauthorized()
        else if (accessLost(failure)) setDenied(true)
        else setError(failure instanceof AdminError ? failure.message : t('Live data could not be refreshed.'))
      } finally {
        pending = false
        if (current) setRefreshing(false)
      }
    }
    void load()
    const timer = window.setInterval(load, 30_000)
    document.addEventListener('visibilitychange', load)
    return () => {
      current = false
      controller.abort()
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', load)
    }
  }, [api, feedId, revision, onUnauthorized])

  const inaccessible = denied || fleet.error === 'denied'
  const currentSource = tracking ? fleet.snapshot : updated && state
  const lastUpdate = tracking ? fleet.snapshot && new Date(fleet.snapshot.asOf) : updated
  const busy = tracking && !denied ? fleet.refreshing : refreshing
  return (
    <section className="transit-screen live-screen" aria-label={t('Live data')}>
      <div className="transit-header">
        <h2>{t('Live data')}</h2>
        <div className="live-refresh">
          {!inaccessible && lastUpdate && <span>{t('Panel refreshed at {date}', { date: lastUpdate.toLocaleTimeString(locale()) })}</span>}
          <button className="secondary" type="button" disabled={busy} onClick={() => {
            if (!refreshing) refresh()
            if (tracking) fleet.refresh()
          }}>
            <RefreshCw size={15} aria-hidden="true" />{busy ? t('Loading…') : t('Refresh')}
          </button>
          <button type="button" className={tracking ? 'secondary' : 'primary'} aria-expanded={tracking} onClick={toggleFleet}>
            {tracking ? <ChevronUp size={16} aria-hidden="true" /> : <ChevronDown size={16} aria-hidden="true" />}
            {tracking ? t('Hide fleet') : t('Show fleet')}
          </button>
        </div>
      </div>
      {inaccessible && <p className="notice" role="alert">{t('Live data is no longer accessible for this agency.')}</p>}
      {fleet.error === 'offline' && <p className="notice" role="alert">{t('Vehicle positions could not be refreshed.')} {fleet.snapshot && t('Showing the last successful update.')}</p>}
      {error && !inaccessible && <p className="notice" role="alert">{error} {updated && t('Showing the last successful update.')}</p>}
      {routeError && <p className="notice" role="alert">{t('Lines could not be loaded. Refresh to choose a line for the alert.')}</p>}
      {!inaccessible && (tracking ? !fleet.snapshot && !fleet.error : !updated && !error) && <p className="muted" role="status">{t('Loading…')}</p>}
      {!tracking && !denied && updated && state && <FleetSummary active={state.activeVehicles} matched={state.matchedVehicles}
        uncertain={state.uncertainVehicles} unmatched={state.unmatchedVehicles} offDuty={state.offDutyVehicles}
        source={state.source} status={state.sourceStatus} />}
      {tracking && !inaccessible && fleet.snapshot && <LiveFleet key={feedId + ':' + (fleet.snapshot.sourceStatus?.revision ?? 'gps')} snapshot={fleet.snapshot} receivedAt={fleet.receivedAt} />}
      {!inaccessible && (state || error) && (
        <div className="live-workspace">
          {state && <PassengerAlerts {...props} alerts={state.alerts} routes={routes} onChanged={refresh} />}
          <LiveConnections {...props} initialUrl={initialUrl} hasKey={state?.hasVehicleKey}
            currentSource={currentSource} onSourceChange={sourceChanged} onDenied={setDenied}
            onKey={() => {
              setState(previous => previous && { ...previous, hasVehicleKey: true })
              refresh()
            }} />
        </div>
      )}
    </section>
  )
}
