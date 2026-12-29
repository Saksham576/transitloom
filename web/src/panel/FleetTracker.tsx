import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { BusFront, ChevronDown, ChevronLeft, ChevronRight, List, Map as MapIcon, RefreshCw } from 'lucide-react'
import { locale, t } from '../i18n'
import type { AdminFleetSnapshot, AdminVehicle } from './adminApi'
import {
  FLEET_PAGE_SIZE, filterVehicles, matchBasis, matchExplanation, matchLabel, matchStatusOf, matchStatuses, positionAgeMs, vehiclePage,
  type MatchStatus, type TripMatch,
} from './fleet'
import { RecordSearch } from './TransitBrowser'

const screenQuery = '(max-width: 860px)'
function subscribeScreen(notify: () => void) {
  const media = window.matchMedia(screenQuery)
  media.addEventListener('change', notify)
  return () => media.removeEventListener('change', notify)
}

function speed(kmh: number | null) {
  return kmh === null ? t('Unknown') : t('{speed} km/h', { speed: kmh.toLocaleString(locale(), { maximumFractionDigits: 1 }) })
}

function delay(seconds: number | null) {
  if (seconds === null) return t('Unknown')
  if (seconds === 0) return t('On time')
  const value = Math.abs(seconds)
  const minutes = Math.floor(value / 60)
  const duration = [
    minutes && t('{n} min', { n: minutes }),
    value % 60 && t('{n} sec', { n: value % 60 }),
  ].filter(Boolean).join(' ')
  return seconds > 0 ? t('{duration} late', { duration }) : t('{duration} early', { duration })
}

function age(ms: number) {
  return ms < 60_000 ? t('{n} sec ago', { n: Math.floor(ms / 1000) }) : t('{n} min ago', { n: Math.floor(ms / 60_000) })
}

const badges: Record<MatchStatus, string> = { matched: 'badge badge-ok', uncertain: 'badge badge-edit', unmatched: 'badge badge-warning', offDuty: 'badge' }

export function VehicleDetails({ vehicle: v }: { vehicle: AdminVehicle }) {
  const status = matchStatusOf(v)
  const explanation = matchExplanation(v.matchReason)
  return (
    <dl className="fleet-details" aria-label={t('Vehicle details')}>
      <div><dt>{t('Line')}</dt><dd>{v.routeLabel ?? v.routeId ?? t('Unknown')}</dd></div>
      <div><dt>{t('Trip ID')}</dt><dd>{v.tripId ?? (status === 'unmatched' ? t('No trip match') : '—')}</dd></div>
      {v.matchStatus && <>
        <div><dt>{t('Trip match')}</dt><dd>{matchLabel(status)}</dd></div>
        <div><dt>{t('Match basis')}</dt><dd>{matchBasis(v.matchMethod)}</dd></div>
      </>}
      {explanation && <div className="fleet-reason"><dt>{t('Reason')}</dt><dd>{explanation}</dd></div>}
      <div><dt>{t('Nearby stop')}</dt><dd>{v.stopName ?? v.stopId ?? t('Unknown')}</dd></div>
      <div><dt>{t('Estimated schedule deviation')}</dt><dd>{delay(v.delaySeconds)}</dd></div>
      <div><dt>{t('Position time')}</dt><dd><time dateTime={v.recordedAt}>{new Date(v.recordedAt).toLocaleTimeString(locale())}</time></dd></div>
      <div><dt>{t('Speed')}</dt><dd>{speed(v.speedKmh)}</dd></div>
      <div><dt>{t('Bearing')}</dt><dd>{v.bearing === null ? t('Unknown') : Math.round(v.bearing) + '°'}</dd></div>
      <div><dt>{t('Coordinates')}</dt><dd>{v.latitude.toFixed(5)}, {v.longitude.toFixed(5)}</dd></div>
    </dl>
  )
}

type Props = { source: AdminFleetSnapshot['source']; vehicles: AdminVehicle[]; asOf: string; elapsedMs: number }

function revealSelection(row: HTMLLIElement | null) {
  row?.scrollIntoView({ block: 'nearest' })
}

export function FleetTracker({ source, vehicles, asOf, elapsedMs }: Props) {
  const [query, setQuery] = useState('')
  const [route, setRoute] = useState('')
  const [match, setMatch] = useState<TripMatch>('all')
  const [selected, setSelected] = useState<string | null>(null)
  const [page, setPage] = useState(1)

  const compact = useSyncExternalStore(subscribeScreen, () => window.matchMedia(screenQuery).matches, () => true)
  const [mapOpen, setMapOpen] = useState(false)
  const [FleetMap, setFleetMap] = useState<typeof import('./FleetMap').default | null>(null)
  const [failed, setFailed] = useState(false)
  const listButton = useRef<HTMLButtonElement>(null)
  const unavailable = useCallback(() => {
    setFailed(true)
    setMapOpen(false)
    listButton.current?.focus({ preventScroll: true })
  }, [])

  const statuses = matchStatuses(source)
  const lines = new Map<string, string>()
  const byLine = new Intl.Collator(locale(), { numeric: true })
  for (const vehicle of vehicles) {
    if (vehicle.routeId) lines.set(vehicle.routeId, vehicle.routeLabel ?? vehicle.routeId)
  }
  const results = filterVehicles(vehicles, query, route, match)
  const pages = Math.max(1, Math.ceil(results.length / FLEET_PAGE_SIZE))
  const current = vehiclePage(results, selected, page)
  const visible = results.slice((current - 1) * FLEET_PAGE_SIZE, current * FLEET_PAGE_SIZE)
  const filtered = !!query || !!route || match !== 'all'
  const chosen = visible.find(v => v.id === selected)
  const missing = selected && !chosen && !vehicles.some(v => v.id === selected)
  const showMap = !failed && (!compact || mapOpen)
  const showList = !compact || !showMap

  const loadMap = showMap && results.length > 0 && !FleetMap
  useEffect(() => {
    if (!loadMap) return
    let current = true
    import('./FleetMap').then(
      module => { if (current) setFleetMap(() => module.default) },
      () => { if (current) unavailable() },
    )
    return () => { current = false }
  }, [loadMap, unavailable])

  function changePage(next: number) {
    setPage(next)
    setSelected(null)
  }

  function filter(text: string, line: string, status: TripMatch) {
    setQuery(text)
    setRoute(line)
    setMatch(status)
    changePage(1)
  }

  return (
    <section className="record-card fleet-tracker" aria-label={t('Vehicles')}>
      <div className="live-heading">
        <h3><BusFront size={19} aria-hidden="true" />{t('Vehicles')}
          <span className="badge" role="status">{t('{shown} of {total}', {
            shown: results.length.toLocaleString(locale()), total: vehicles.length.toLocaleString(locale()),
          })}</span>
        </h3>
        <span className="fleet-interval muted"><RefreshCw size={14} aria-hidden="true" />{t('Refreshes every 15 seconds')}</span>
      </div>
      <div className="fleet-filters">
        <RecordSearch label={t('Search vehicle ID')} value={query} onChange={text => filter(text, route, match)} />
        <label className="field">
          <select aria-label={t('Line')} value={route} onChange={event => filter(query, event.target.value, match)}>
            <option value="">{t('All lines')}</option>
            {route && !lines.has(route) && <option value={route}>{route}</option>}
            {[...lines].sort((a, b) => byLine.compare(a[1], b[1])).map(([id, label]) =>
              <option key={id} value={id}>{label === id ? id : label + ' · ' + id}</option>)}
          </select>
        </label>
        <div className="segments" role="group" aria-label={t('Trip match')}>
          {(['all', ...statuses] as const).map(status =>
            <button type="button" key={status} className={match === status ? 'segment selected' : 'segment'}
              aria-pressed={match === status} onClick={() => filter(query, route, status)}>
              {status === 'all' ? t('All') : matchLabel(status)}
            </button>)}
        </div>
      </div>
      {compact && results.length > 0 && <div className="segments fleet-modes" role="group" aria-label={t('Vehicle view')}>
        <button ref={listButton} type="button" className={showList ? 'segment selected' : 'segment'}
          aria-pressed={showList} onClick={() => setMapOpen(false)}>
          <List size={16} aria-hidden="true" />{t('List')}
        </button>
        <button type="button" className={showMap ? 'segment selected' : 'segment'}
          aria-pressed={showMap} disabled={failed} onClick={() => setMapOpen(true)}>
          <MapIcon size={16} aria-hidden="true" />{t('Map')}
        </button>
      </div>}
      {failed && <p className="notice fleet-failure" role="status">
        {t('Map unavailable. You can still use the vehicle list.')}
        <button type="button" className="secondary" onClick={() => { setFailed(false); setMapOpen(true) }}>{t('Try again')}</button>
      </p>}
      {missing && <p className="record-empty" role="status">{t('No current position for {id}.', { id: selected })}</p>}
      {!results.length && <div className="fleet-empty">
        <p>{filtered ? t('No vehicles match these filters.') : t('No current vehicles to display.')}</p>
        {filtered && <button type="button" className="secondary" onClick={() => filter('', '', 'all')}>{t('Clear filters')}</button>}
      </div>}
      <div className={failed ? 'fleet-browser no-map' : 'fleet-browser'} hidden={!results.length}>
        <div className="fleet-list" hidden={!showList}>
          <ul className="record-rows fleet-rows" key={current}>
            {visible.map(v => {
              const expanded = selected === v.id
              const status = matchStatusOf(v)
              return (
                <li key={v.id} ref={expanded && showList ? revealSelection : undefined}>
                  <button type="button" className="record-option fleet-row" aria-expanded={expanded}
                    onClick={() => { setPage(current); setSelected(expanded ? null : v.id) }}>
                    <strong>{v.id}</strong>
                    <span className="fleet-line">{v.routeId ? t('Line {line}', { line: v.routeLabel ?? v.routeId }) : '—'}</span>
                    <span className={badges[status]}>{matchLabel(status)}</span>
                    <span className="fleet-speed">{speed(v.speedKmh)}</span>
                    <time className="muted" dateTime={v.recordedAt}>{age(positionAgeMs(v.recordedAt, asOf, elapsedMs))}</time>
                    <ChevronDown size={16} aria-hidden="true" />
                  </button>
                  {expanded && <VehicleDetails vehicle={v} />}
                </li>
              )
            })}
          </ul>
          {pages > 1 && <div className="record-pages">
            <button type="button" className="ghost" aria-label={t('Previous')} disabled={current <= 1} onClick={() => changePage(current - 1)}><ChevronLeft size={18} aria-hidden="true" /></button>
            <span>{t('Page {page} of {pages}', { page: current, pages })}</span>
            <button type="button" className="ghost" aria-label={t('Next')} disabled={current >= pages} onClick={() => changePage(current + 1)}><ChevronRight size={18} aria-hidden="true" /></button>
          </div>}
        </div>
        {!failed && (showMap || FleetMap) && results.length > 0 && <div className="fleet-map-pane" hidden={!showMap}>
          {FleetMap
            ? <FleetMap vehicles={results} statuses={statuses} selectedId={chosen?.id ?? null} onSelect={setSelected} onUnavailable={unavailable} />
            : <p className="record-empty" role="status">{t('Loading the map…')}</p>}
          {compact && chosen && <>
            <strong className="fleet-map-id">{chosen.id}</strong>
            <VehicleDetails vehicle={chosen} />
          </>}
        </div>}
      </div>
    </section>
  )
}
