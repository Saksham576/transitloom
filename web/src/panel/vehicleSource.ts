import { serverText, t } from '../i18n'
import type { SavedVehicleSource, VehicleSourceDraft, VehicleSourceStatus } from './adminApi'

export function sourceDraft(saved: SavedVehicleSource | null): VehicleSourceDraft {
  if (!saved) return { enabled: false, url: '', authKind: 'none', intervalSeconds: 30 }
  const { enabled, url, authKind, intervalSeconds, revision } = saved
  return { enabled, url, authKind, intervalSeconds, revision }
}

export function changeDraft(current: VehicleSourceDraft, change: Partial<VehicleSourceDraft>): VehicleSourceDraft {
  const next = { ...current, ...change }
  if (next.url !== current.url || next.authKind !== current.authKind || next.authKind === 'none' || !next.secret) delete next.secret
  return next
}

export function connectionLabel(state: VehicleSourceStatus['state']) {
  return state === 'live' ? t('Connected') : state === 'waiting' ? t('Waiting for data') : t('Connection issue')
}

export function sourceProblem(code: string | null) {
  switch (code) {
    case 'unauthorized':
    case 'forbidden': return t('The agency API rejected access. Check the authentication method and key.')
    case 'credentialUnavailable': return serverText('The server cannot use this vehicle source credential. Check the encryption key.')
    case 'busy': return t('Another request is running. Try again shortly.')
    case 'rateLimited': return t('The agency API rate limit was reached.')
    case 'timeout': return t('The agency API did not respond in time.')
    case 'network':
    case 'serverError': return t('The agency API is unreachable. Check the address and service.')
    case 'redirect': return t('Redirects are blocked. Enter the final HTTPS address.')
    case 'invalidSource': return t('Enter a public HTTPS address without credentials or query parameters.')
    case 'contentType': return t('The agency API must return application/json.')
    case 'tooLarge': return t('The response exceeds 5 MiB or 2,000 vehicles.')
    case 'invalidResponse':
    case 'invalidSnapshot': return t('Check the JSON format, required fields and duplicate vehicle IDs.')
    case 'noCurrentPositions': return t('All positions are outside the time window. Check the vehicle clocks.')
    case 'scheduleUnavailable':
    case 'scheduleChanged': return t('The published schedule could not be read. Try again shortly.')
    default: return t('The agency vehicle API could not be refreshed.')
  }
}
