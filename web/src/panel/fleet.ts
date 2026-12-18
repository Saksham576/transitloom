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
