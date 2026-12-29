import { t } from '../i18n'
import type { AdminFleetSnapshot, AdminVehicle } from './adminApi'

export type MatchStatus = 'matched' | 'uncertain' | 'unmatched' | 'offDuty'
export type TripMatch = 'all' | MatchStatus

const AGENCY_STATUSES: MatchStatus[] = ['matched', 'uncertain', 'unmatched', 'offDuty']
const GPS_STATUSES: MatchStatus[] = ['matched', 'unmatched']
export const matchStatuses = (source?: AdminFleetSnapshot['source']) => source === 'agencyApi' ? AGENCY_STATUSES : GPS_STATUSES

export function matchStatusOf(v: Pick<AdminVehicle, 'matchStatus' | 'tripId'>): MatchStatus {
  if (!v.matchStatus) return v.tripId ? 'matched' : 'unmatched'
  return AGENCY_STATUSES.find(status => status === v.matchStatus) ?? 'uncertain'
}

export function countMatches(vehicles: Pick<AdminVehicle, 'matchStatus' | 'tripId'>[]) {
  const counts = { matched: 0, uncertain: 0, unmatched: 0, offDuty: 0 }
  for (const vehicle of vehicles) counts[matchStatusOf(vehicle)]++
  return counts
}

export function matchLabel(status: MatchStatus) {
  switch (status) {
    case 'matched': return t('Matched')
    case 'uncertain': return t('Uncertain')
    case 'unmatched': return t('Unmatched')
    case 'offDuty': return t('Off duty')
  }
}

export function matchBasis(method?: string) {
  switch (method) {
    case 'reported': return t('Agency report')
    case 'continuity': return t('Consistent with the previous trip')
    case 'inferred': return t('Estimated from the schedule')
    default: return '—'
  }
}

export function matchExplanation(reason?: string) {
  switch (reason) {
    case 'ambiguous': return t('Several trips fit this position and time.')
    case 'reportedConflict': return t('The agency’s trip ID is not in the schedule, or does not fit the position, time, line or previous trip.')
    case 'noCandidate': return t('No trip fits this position and time.')
    case 'noSchedule': return t('There is no published schedule to match.')
    case 'unknownLine': return t('The agency’s line is not in the published schedule.')
    case 'invalidStatus': return t('The agency sent an invalid service status.')
    case 'insufficientEvidence': return t('The nearest stop has no scheduled time.')
    case 'reportedOffDuty': return t('The agency reports this vehicle out of service.')
    default: return null
  }
}

export function positionAgeMs(recordedAt: string, asOf: string, elapsedMs: number) {
  return Math.max(0, Date.parse(asOf) - Date.parse(recordedAt) + elapsedMs)
}

export function isActive(ageMs: number) {
  return ageMs <= 300_000
}

export function filterVehicles<T extends Pick<AdminVehicle, 'id' | 'routeId' | 'tripId' | 'matchStatus'>>(
  vehicles: T[], query: string, routeId: string, match: TripMatch,
) {
  const id = query.trim().toLowerCase()
  return vehicles.filter(vehicle =>
    (!id || vehicle.id.toLowerCase().includes(id)) &&
    (!routeId || vehicle.routeId === routeId) &&
    (match === 'all' || matchStatusOf(vehicle) === match),
  )
}

export const FLEET_PAGE_SIZE = 50

export function vehiclePage(results: Pick<AdminVehicle, 'id'>[], selectedId: string | null, page: number) {
  const index = selectedId === null ? -1 : results.findIndex(v => v.id === selectedId)
  if (index >= 0) return Math.floor(index / FLEET_PAGE_SIZE) + 1
  return Math.min(page, Math.max(1, Math.ceil(results.length / FLEET_PAGE_SIZE)))
}

export function fleetPoints(vehicles: Pick<AdminVehicle, 'id' | 'latitude' | 'longitude' | 'tripId' | 'matchStatus'>[], selectedId: string | null = null) {
  return {
    type: 'FeatureCollection' as const,
    features: vehicles.map(v => ({
      type: 'Feature' as const,
      geometry: { type: 'Point' as const, coordinates: [v.longitude, v.latitude] },
      properties: { id: v.id, status: matchStatusOf(v), selected: Number(v.id === selectedId) },
    })),
  }
}
