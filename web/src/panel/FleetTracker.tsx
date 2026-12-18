import { useState } from 'react'
import { BusFront, ChevronDown, ChevronLeft, ChevronRight, RefreshCw } from 'lucide-react'
import { locale, t } from '../i18n'
import type { AdminVehicle } from './adminApi'
import { filterVehicles, positionAgeMs, type TripMatch } from './fleet'
import { RecordSearch } from './TransitBrowser'

const PAGE_SIZE = 50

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

export function VehicleDetails({ vehicle: v }: { vehicle: AdminVehicle }) {
  return (
    <dl className="fleet-details" aria-label={t('Vehicle details')}>
      <div><dt>{t('Line')}</dt><dd>{v.routeLabel ?? v.routeId ?? t('Unknown')}</dd></div>
      <div><dt>{t('Trip ID')}</dt><dd>{v.tripId ?? t('No trip match')}</dd></div>
      <div><dt>{t('Nearby stop')}</dt><dd>{v.stopName ?? v.stopId ?? t('Unknown')}</dd></div>
      <div><dt>{t('Estimated schedule deviation')}</dt><dd>{delay(v.delaySeconds)}</dd></div>
      <div><dt>{t('Position time')}</dt><dd><time dateTime={v.recordedAt}>{new Date(v.recordedAt).toLocaleTimeString(locale())}</time></dd></div>
      <div><dt>{t('Speed')}</dt><dd>{speed(v.speedKmh)}</dd></div>
      <div><dt>{t('Bearing')}</dt><dd>{v.bearing === null ? t('Unknown') : Math.round(v.bearing) + '°'}</dd></div>
      <div><dt>{t('Coordinates')}</dt><dd>{v.latitude.toFixed(5)}, {v.longitude.toFixed(5)}</dd></div>
    </dl>
  )
}

type Props = { vehicles: AdminVehicle[]; asOf: string; elapsedMs: number }

function revealSelection(row: HTMLLIElement | null) {
  row?.scrollIntoView({ block: 'nearest' })
}

export function FleetTracker({ vehicles, asOf, elapsedMs }: Props) {
  const [query, setQuery] = useState('')
  const [route, setRoute] = useState('')
  const [match, setMatch] = useState<TripMatch>('all')
  const [selected, setSelected] = useState<string | null>(null)
  const [page, setPage] = useState(1)

  const lines = new Map<string, string>()
  const byLine = new Intl.Collator(locale(), { numeric: true })
  for (const vehicle of vehicles) {
    if (vehicle.routeId) lines.set(vehicle.routeId, vehicle.routeLabel ?? vehicle.routeId)
  }
  const results = filterVehicles(vehicles, query, route, match)
  const pages = Math.max(1, Math.ceil(results.length / PAGE_SIZE))
  const current = Math.min(page, pages)
  const visible = results.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE)
  const filtered = !!query || !!route || match !== 'all'
  const missing = selected && !vehicles.some(v => v.id === selected)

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
          {(['all', 'matched', 'unmatched'] as const).map(status =>
            <button type="button" key={status} className={match === status ? 'segment selected' : 'segment'}
              aria-pressed={match === status} onClick={() => filter(query, route, status)}>
              {status === 'all' ? t('All') : status === 'matched' ? t('Matched') : t('Unmatched')}
            </button>)}
        </div>
      </div>
      {missing && <p className="record-empty" role="status">{t('No current position for {id}.', { id: selected })}</p>}
      {!results.length && <div className="fleet-empty">
        <p>{filtered ? t('No vehicles match these filters.') : t('Only positions from the vehicle GPS bridge appear here.')}</p>
        {filtered && <button type="button" className="secondary" onClick={() => filter('', '', 'all')}>{t('Clear filters')}</button>}
      </div>}
      {results.length > 0 && <ul className="record-rows fleet-rows" key={current}>
        {visible.map(v => {
          const expanded = selected === v.id
          return (
            <li key={v.id} ref={expanded ? revealSelection : undefined}>
              <button type="button" className="record-option fleet-row" aria-expanded={expanded}
                onClick={() => setSelected(expanded ? null : v.id)}>
                <strong>{v.id}</strong>
                <span className="fleet-line">{v.routeId ? t('Line {line}', { line: v.routeLabel ?? v.routeId }) : '—'}</span>
                <span className={v.tripId ? 'badge badge-ok' : 'badge badge-warning'}>{v.tripId ? t('Matched') : t('Unmatched')}</span>
                <span className="fleet-speed">{speed(v.speedKmh)}</span>
                <time className="muted" dateTime={v.recordedAt}>{age(positionAgeMs(v.recordedAt, asOf, elapsedMs))}</time>
                <ChevronDown size={16} aria-hidden="true" />
              </button>
              {expanded && <VehicleDetails vehicle={v} />}
            </li>
          )
        })}
      </ul>}
      {pages > 1 && <div className="record-pages">
        <button type="button" className="ghost" aria-label={t('Previous')} disabled={current <= 1} onClick={() => changePage(current - 1)}><ChevronLeft size={18} aria-hidden="true" /></button>
        <span>{t('Page {page} of {pages}', { page: current, pages })}</span>
        <button type="button" className="ghost" aria-label={t('Next')} disabled={current >= pages} onClick={() => changePage(current + 1)}><ChevronRight size={18} aria-hidden="true" /></button>
      </div>}
    </section>
  )
}
