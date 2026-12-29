import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import type { AdminVehicle } from './adminApi'
import { FleetTracker, VehicleDetails } from './FleetTracker'

const vehicle: AdminVehicle = {
  id: 'Bus-1', recordedAt: '2026-12-18T06:12:00Z', latitude: 38.4, longitude: 27.1,
  bearing: null, speedKmh: null, routeId: 'R1', routeLabel: 'M1', tripId: null,
  stopId: null, stopName: null, delaySeconds: null,
}

it('keeps the line of an unmatched vehicle and distinguishes unknown speed from zero', () => {
  const html = renderToStaticMarkup(<VehicleDetails vehicle={vehicle} />)
  expect(html).toContain('M1')
  expect(html).toContain('No trip match')
  expect(html).toContain('Unknown')
  expect(html).not.toContain('0 km/h')
  expect(html).not.toContain('On time')
  const stopped = renderToStaticMarkup(<VehicleDetails vehicle={{ ...vehicle, speedKmh: 0 }} />)
  expect(stopped).toContain('0 km/h')
})

it('shows a nearby stop and the direction of the estimated delay', () => {
  for (const [delaySeconds, text] of [[120, '2 min late'], [-120, '2 min early'], [0, 'On time']] as const) {
    const html = renderToStaticMarkup(<VehicleDetails vehicle={{ ...vehicle, tripId: 'T1', stopName: 'Konak', delaySeconds }} />)
    expect(html).toContain('Konak')
    expect(html).toContain(text)
  }
})

it('limits the list to 50 rows while counting the entire fleet', () => {
  const vehicles = Array.from({ length: 51 }, (_, i) => ({ ...vehicle, id: 'Bus-' + (i + 1) }))
  const html = renderToStaticMarkup(<FleetTracker source="gps" vehicles={vehicles} asOf={vehicle.recordedAt} elapsedMs={0} />)
  expect(html).toContain('Bus-50')
  expect(html).not.toContain('Bus-51')
  expect(html).toContain('Page 1 of 2')
  expect(html).toContain('51 of 51')
})

it('explains an agency decision in words, and never shows a guessed trip', () => {
  const render = (extra: Partial<AdminVehicle>) => renderToStaticMarkup(<VehicleDetails vehicle={{ ...vehicle, ...extra }} />)
  const uncertain = render({ matchStatus: 'uncertain', matchMethod: 'none', matchReason: 'ambiguous' })
  for (const text of ['Uncertain', 'Several trips fit']) expect(uncertain).toContain(text)
  expect(uncertain).not.toContain('No trip match')
  const followed = render({ tripId: 'T1', matchStatus: 'matched', matchMethod: 'continuity' })
  for (const text of ['T1', 'Consistent with the previous trip']) expect(followed).toContain(text)
  expect(followed).not.toContain('Reason')
  expect(render({})).not.toContain('Match basis')
})

it('offers the four agency filters, but only two for GPS', () => {
  const render = (source: 'gps' | 'agencyApi') => renderToStaticMarkup(<FleetTracker source={source} vehicles={[vehicle]} asOf={vehicle.recordedAt} elapsedMs={0} />)
  for (const text of ['Uncertain', 'Off duty']) {
    expect(render('agencyApi')).toContain(text)
    expect(render('gps')).not.toContain(text)
  }
})
