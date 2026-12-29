import { afterEach, expect, it, vi } from 'vitest'
import { AdminApi, AdminError, UnauthorizedError, type AdminFleetSnapshot } from './adminApi'
import { countMatches, filterVehicles, fleetPoints, isActive, matchExplanation, matchStatusOf, matchStatuses, positionAgeMs } from './fleet'
import { watchFleet } from './useFleet'

it('expires a report only after five minutes of server age plus elapsed time', () => {
  const recorded = '2026-12-18T06:12:00Z'
  expect(positionAgeMs(recorded, '2026-12-18T06:16:59Z', 1000)).toBe(300_000)
  expect(positionAgeMs('2026-12-18T06:13:00Z', recorded, 0)).toBe(0)
  expect(isActive(300_000)).toBe(true)
  expect(isActive(300_001)).toBe(false)
})

it('combines vehicle ID, published route ID and trip match filters', () => {
  const vehicles = [
    { id: 'Bus-1', routeId: 'R1', tripId: null },
    { id: 'Bus-2', routeId: 'R1', tripId: 'T1' },
    { id: 'Bus-3', routeId: 'R2', tripId: null },
    { id: 'Tram-1', routeId: null, tripId: null },
  ]
  expect(filterVehicles(vehicles, ' bus ', 'R1', 'unmatched')).toEqual([vehicles[0]])
  expect(filterVehicles(vehicles, '', '', 'matched')).toEqual([vehicles[1]])
  expect(filterVehicles(vehicles, '-1', '', 'all')).toEqual([vehicles[0], vehicles[3]])
  expect(filterVehicles(vehicles, '', '', 'unmatched')).toHaveLength(3)
})

it('puts every vehicle in one group, on the map as in the list', () => {
  const at = { latitude: 38, longitude: 27, routeId: null, tripId: null }
  const vehicles = [
    { ...at, id: 'a', tripId: 'T1', matchStatus: 'matched' }, { ...at, id: 'b', matchStatus: 'uncertain' },
    { ...at, id: 'c', matchStatus: 'unmatched' }, { ...at, id: 'd', matchStatus: 'offDuty' },
    { ...at, id: 'e', tripId: 'T1', matchStatus: 'added later' }, { ...at, id: 'f', tripId: 'T1' }, { ...at, id: 'g' },
  ]
  expect(vehicles.map(matchStatusOf)).toEqual(['matched', 'uncertain', 'unmatched', 'offDuty', 'uncertain', 'matched', 'unmatched'])
  const counts = countMatches(vehicles)
  expect(counts).toEqual({ matched: 2, uncertain: 2, unmatched: 2, offDuty: 1 })
  for (const status of matchStatuses('agencyApi')) {
    const results = filterVehicles(vehicles, '', '', status)
    const listIds = results.map(v => v.id)
    const mapIds = fleetPoints(results).features.map(point => point.properties.id)
    expect(mapIds).toEqual(listIds)
    expect(listIds).toHaveLength(counts[status])
  }
  expect(matchStatuses('gps')).toEqual(['matched', 'unmatched'])
  expect(matchExplanation('added later')).toBeNull()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('passes the abort signal to the feed endpoint and preserves permission failures', async () => {
  const api = new AdminApi()
  const { signal } = new AbortController()
  const fetch = vi.fn().mockResolvedValueOnce(new Response(null, { status: 404 }))
    .mockResolvedValueOnce(new Response(null, { status: 403 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
  vi.stubGlobal('fetch', fetch)
  await expect(api.vehicles('A', signal)).rejects.toMatchObject({ status: 404 })
  expect(fetch).toHaveBeenCalledWith('/admin/v1/feeds/A/vehicles', expect.objectContaining({ method: 'GET', signal }))
  await expect(api.vehicles('A', signal)).rejects.toMatchObject({ status: 403 })
  await expect(api.vehicles('A', signal)).rejects.toBeInstanceOf(UnauthorizedError)
})

function pollingTest() {
  vi.useFakeTimers()
  const tab = Object.assign(new EventTarget(), { hidden: false })
  vi.stubGlobal('document', tab)
  vi.stubGlobal('window', globalThis)
  const vehicles = vi.fn<AdminApi['vehicles']>()
  const update = vi.fn()
  const signOut = vi.fn()
  const start = () => watchFleet({ vehicles }, 'A', update, signOut)
  return { tab, vehicles, update, signOut, start }
}

it('uses the panel routes for source management and keeps provider errors separate from sign-in', async () => {
  const api = new AdminApi()
  const draft = { enabled: true, url: 'https://agency.example.org/fleet', authKind: 'bearer', intervalSeconds: 30, secret: 'sample' } as const
  const fetch = vi.fn()
    .mockResolvedValueOnce(Response.json({ configured: false }))
    .mockResolvedValueOnce(Response.json({ error: 'Test failed', errorCode: 'unauthorized' }, { status: 422 }))
    .mockResolvedValueOnce(Response.json({ configured: true, revision: 'rev' }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetch)
  const path = '/admin/v1/feeds/A/vehicle-source'
  expect(await api.vehicleSource('A')).toEqual({ configured: false })
  await expect(api.testVehicleSource('A', draft)).rejects.toMatchObject({ status: 422, errorCode: 'unauthorized' })
  const saved = await api.saveVehicleSource('A', draft)
  await api.deleteVehicleSource('A', saved.revision)
  expect(fetch.mock.calls.map(([url, init]) => [url, init.method])).toEqual([
    [path, 'GET'], [path + '/test', 'POST'], [path, 'PUT'], [path, 'DELETE'],
  ])
  expect(fetch.mock.calls[2][1].body).toBe(JSON.stringify(draft))
  expect(fetch.mock.calls[3][1].headers['If-Match']).toBe('"rev"')
})

it('limits polling to one request, pauses when hidden and discards late results', async () => {
  const { tab, vehicles, update, start } = pollingTest()
  let resolveLate!: (value: AdminFleetSnapshot) => void
  vehicles.mockReturnValue(new Promise(resolve => { resolveLate = resolve }))
  const watcher = start()
  watcher.refresh()
  expect(vehicles).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(10_000)
  expect(vehicles.mock.calls[0][1].aborted).toBe(true)
  expect(update).toHaveBeenLastCalledWith(expect.objectContaining({ error: 'offline', refreshing: false }))
  await vi.advanceTimersByTimeAsync(4999)
  expect(vehicles).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(vehicles).toHaveBeenCalledTimes(2)
  tab.hidden = true
  tab.dispatchEvent(new Event('visibilitychange'))
  expect(vehicles.mock.calls[1][1].aborted).toBe(true)
  await vi.advanceTimersByTimeAsync(60_000)
  expect(vehicles).toHaveBeenCalledTimes(2)
  tab.hidden = false
  tab.dispatchEvent(new Event('visibilitychange'))
  expect(vehicles).toHaveBeenCalledTimes(3)
  watcher.stop()
  expect(vehicles.mock.calls[2][1].aborted).toBe(true)
  update.mockClear()
  resolveLate({ source: 'gps', asOf: '2026-12-18T06:12:00Z', vehicles: [] })
  await vi.advanceTimersByTimeAsync(15_000)
  expect(update).not.toHaveBeenCalled()
})

it('keeps the snapshot only for network errors and clears it on loss of access', async () => {
  const { vehicles, update, signOut, start } = pollingTest()
  const snapshot = { source: 'gps' as const, asOf: '2026-12-18T06:12:00Z', vehicles: [] }
  vehicles.mockResolvedValueOnce(snapshot).mockRejectedValueOnce(new Error())
    .mockRejectedValueOnce(new AdminError('forbidden', [], 403)).mockRejectedValueOnce(new Error())
    .mockRejectedValueOnce(new UnauthorizedError())
  const watcher = start()
  await vi.advanceTimersByTimeAsync(15_000)
  expect(update).toHaveBeenLastCalledWith(expect.objectContaining({ snapshot, error: 'offline' }))
  await watcher.refresh()
  expect(update).toHaveBeenLastCalledWith(expect.objectContaining({ snapshot: null, error: 'denied' }))
  await watcher.refresh()
  expect(update).toHaveBeenLastCalledWith(expect.objectContaining({ snapshot: null, error: 'denied' }))
  await watcher.refresh()
  expect(signOut).toHaveBeenCalledOnce()
  watcher.stop()
})
