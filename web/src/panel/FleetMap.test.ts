import { expect, it } from 'vitest'
import { fleetPoints, vehiclePage } from './fleet'

const position = { id: 'a', latitude: 38.4189, longitude: 27.1287, tripId: 'T1' }

it('places points in longitude, latitude order and keeps vehicles sharing a stop distinct', () => {
  const { features } = fleetPoints([position, { ...position, id: 'b', tripId: null }])
  expect(features[0].geometry.coordinates).toEqual([27.1287, 38.4189])
  expect(features.map(point => point.properties.id)).toEqual(['a', 'b'])
  expect(features.map(point => point.properties.status)).toEqual(['matched', 'unmatched'])
})

it('clears all points for an empty result', () => {
  expect(fleetPoints([])).toEqual({ type: 'FeatureCollection', features: [] })
})

it('marks only the selected ID for highlighting inside a cluster', () => {
  const reports = [position, { ...position, id: 'b' }]
  expect(fleetPoints(reports, 'b').features.map(point => point.properties.selected)).toEqual([0, 1])
  expect(fleetPoints(reports, null).features.map(point => point.properties.selected)).toEqual([0, 0])
})

it('uses the selected vehicle’s position in the filtered results, even after a refresh', () => {
  const vehicles = Array.from({ length: 100 }, (_, i) => ({ id: String(i + 1) }))
  expect(vehiclePage(vehicles, '50', 2)).toBe(1)
  expect(vehiclePage(vehicles, '51', 1)).toBe(2)
  expect(vehiclePage(vehicles.slice(1), '51', 2)).toBe(1)
  expect(vehiclePage(vehicles, null, 2)).toBe(2)
  expect(vehiclePage([], '51', 2)).toBe(1)
})
