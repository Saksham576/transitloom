import type { AdminVehicle } from './adminApi'

export type TripMatch = 'all' | 'matched' | 'unmatched'

export function positionAgeMs(recordedAt: string, asOf: string, elapsedMs: number) {
  return Math.max(0, Date.parse(asOf) - Date.parse(recordedAt) + elapsedMs)
}

export function isActive(ageMs: number) {
  return ageMs <= 300_000
}

export function filterVehicles<T extends Pick<AdminVehicle, 'id' | 'routeId' | 'tripId'>>(
  vehicles: T[], query: string, routeId: string, match: TripMatch,
) {
  const id = query.trim().toLowerCase()
  return vehicles.filter(vehicle =>
    (!id || vehicle.id.toLowerCase().includes(id)) &&
    (!routeId || vehicle.routeId === routeId) &&
    (match === 'all' || (match === 'matched') === !!vehicle.tripId),
  )
}

export const FLEET_PAGE_SIZE = 50

export function vehiclePage(results: Pick<AdminVehicle, 'id'>[], selectedId: string | null, page: number) {
  const index = selectedId === null ? -1 : results.findIndex(v => v.id === selectedId)
  if (index >= 0) return Math.floor(index / FLEET_PAGE_SIZE) + 1
  return Math.min(page, Math.max(1, Math.ceil(results.length / FLEET_PAGE_SIZE)))
}

export function fleetPoints(vehicles: Pick<AdminVehicle, 'id' | 'latitude' | 'longitude' | 'tripId'>[], selectedId: string | null = null) {
  return {
    type: 'FeatureCollection' as const,
    features: vehicles.map(v => ({
      type: 'Feature' as const,
      geometry: { type: 'Point' as const, coordinates: [v.longitude, v.latitude] },
      properties: { id: v.id, matched: !!v.tripId, selected: Number(v.id === selectedId) },
    })),
  }
}
