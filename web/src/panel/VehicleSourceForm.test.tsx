import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, expect, it, vi } from 'vitest'
import { setLang } from '../i18n'
import { AdminApi, type SavedVehicleSource, type VehicleSourceStatus } from './adminApi'
import { VehicleSourceForm } from './VehicleSourceForm'
import { SourceHealth, TestReport } from './VehicleSourceStatus'
import { changeDraft, sourceDraft } from './vehicleSource'

const status: VehicleSourceStatus = {
  revision: 'r1', state: 'live', lastSuccessAt: '2026-12-18T12:45:00Z', lastAttemptAt: '2026-12-18T12:45:00Z',
  nextAttemptAt: '2026-12-18T12:45:30Z', errorCode: null, hasSchedule: true,
  stats: { total: 10, valid: 7, matched: 3, uncertain: 4, unmatched: 0, offDuty: 5, stale: 2, future: 1 },
}
const saved: SavedVehicleSource = {
  configured: true, enabled: true, revision: 'r1', authKind: 'bearer', url: 'https://agency.example/fleet',
  intervalSeconds: 15, hasSecret: true, sourceStatus: status,
}
afterEach(() => { setLang('en'); vi.unstubAllGlobals() })

it('starts disabled and retains only compatible credentials, never copying the read model into a write', () => {
  expect(sourceDraft(null)).toEqual({ enabled: false, url: '', authKind: 'none', intervalSeconds: 30 })
  const draft = sourceDraft(saved)
  expect(draft).toEqual({ enabled: true, url: saved.url, authKind: 'bearer', intervalSeconds: 15, revision: 'r1' })
  const replacement = changeDraft(draft, { secret: 'new' })
  expect(changeDraft(replacement, { url: 'https://other.example/fleet' }).secret).toBeUndefined()
  expect(changeDraft(replacement, { authKind: 'apiKey' }).secret).toBeUndefined()
  expect(changeDraft(replacement, { intervalSeconds: 60 }).secret).toBe('new')
})

it('renders the stored key as a marker and an empty password field in both languages', () => {
  for (const lang of ['en', 'tr'] as const) {
    setLang(lang)
    const html = renderToStaticMarkup(<VehicleSourceForm api={new AdminApi()} feedId="a" saved={saved}
      onSaved={vi.fn()} onDenied={vi.fn()} onUnauthorized={vi.fn()} onReload={vi.fn()} />)
    for (const text of ['type="password"', 'autoComplete="new-password"', saved.url,
      ...(lang === 'tr' ? ['Kayıtlı', 'Bağlantıyı test et', 'Bağlantıyı sil'] : ['Saved', 'Test connection', 'Delete connection'])]) expect(html).toContain(text)
    expect(html).not.toContain('r1')
  }
})

it('reports usable, matched and rejected measurements and the schedule separately', () => {
  const html = renderToStaticMarkup(<TestReport report={{ ...status, hasSchedule: false }} />)
  for (const text of ['>10<', '>7<', '>3<', '>4<', '>0<', '>5<', '2 stale', '1 future', 'first measurement', 'No published schedule']) expect(html).toContain(text)
  expect(renderToStaticMarkup(<TestReport report={{ ...status, stats: { total: 0, valid: 0, matched: 0, uncertain: 0, unmatched: 0, offDuty: 0, stale: 0, future: 0 } }} />)).toContain('empty list')
})

it('distinguishes stale responses, rejected credentials, and interrupted polling from a healthy connection', () => {
  const render = (s: VehicleSourceStatus) => renderToStaticMarkup(<SourceHealth status={s} active={3} />)
  for (const text of ['Connected', 'Last successful fetch', 'Last attempt', 'Next attempt', '2 stale']) expect(render(status)).toContain(text)
  const failed = { ...status, state: 'error' as const, errorCode: 'unauthorized', nextAttemptAt: null }
  for (const text of ['rejected', 'Polling paused', 'Showing the last successful update.']) expect(render(failed)).toContain(text)
  expect(render({ ...failed, errorCode: 'noCurrentPositions' })).toContain('outside the time window')
  expect(render({ ...failed, errorCode: 'rateLimited' })).toContain('rate limit')
})

it('keeps count details for a rejected test without returning credentials or upstream text', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({ ...status, errorCode: 'noCurrentPositions', error: 'Test failed' }, { status: 422 })))
  await expect(new AdminApi().testVehicleSource('a', sourceDraft(saved))).rejects.toMatchObject({ report: { stats: status.stats, hasSchedule: true } })
})

it('blocks writes from stale settings and explains how to recover without showing old success', () => {
  const html = renderToStaticMarkup(<VehicleSourceForm api={new AdminApi()} feedId="a" saved={saved}
    stale notice="Old success" onSaved={vi.fn()} onDenied={vi.fn()} onUnauthorized={vi.fn()} onReload={vi.fn()} />)
  expect(html).toContain('Reload settings')
  expect(html).toContain('<fieldset disabled')
  for (const text of ['Old success', 'Delete connection', 'type="submit"']) expect(html).not.toContain(text)
})

it('explains passenger visibility and starts a new connection with polling disabled', () => {
  const html = renderToStaticMarkup(<VehicleSourceForm api={new AdminApi()} feedId="a" saved={null}
    onSaved={vi.fn()} onDenied={vi.fn()} onUnauthorized={vi.fn()} onReload={vi.fn()} />)
  expect(html).not.toContain('type="password"')
  expect(html).not.toContain('Delete connection')
  expect(html).toContain('Public GPS and GTFS-RT feeds stay unchanged.')
  expect(html).toContain('With polling off')
})
