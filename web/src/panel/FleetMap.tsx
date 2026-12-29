import { memo, useEffect, useEffectEvent, useRef, useState } from 'react'
import { LngLatBounds, Map as MapLibreMap, NavigationControl, type GeoJSONSource } from 'maplibre-gl'
import { Scan } from 'lucide-react'
import { t } from '../i18n'
import { basemap, reducedMotion, useBasemap } from '../mapSetup'
import type { AdminVehicle } from './adminApi'
import { fleetPoints, matchLabel, type MatchStatus } from './fleet'

type FleetMapProps = {
  vehicles: AdminVehicle[]
  statuses: MatchStatus[]
  selectedId: string | null
  onSelect: (id: string) => void
  onUnavailable: () => void
}

const SOURCE = 'fleet'
const CLUSTER_ZOOM = 15
const COLORS: Record<MatchStatus, string> = { matched: '#08785a', uncertain: '#7446c4', unmatched: '#be5700', offDuty: '#5d6675' }
const duration = () => reducedMotion() ? 0 : 350

function fit(map: MapLibreMap, vehicles: AdminVehicle[], animate: boolean) {
  if (!vehicles.length) return
  const bounds = new LngLatBounds()
  for (const v of vehicles) bounds.extend([v.longitude, v.latitude])
  // Keep a count visible if all filtered vehicles share the same position.
  map.fitBounds(bounds, { padding: 48, maxZoom: vehicles.length > 1 ? CLUSTER_ZOOM : CLUSTER_ZOOM + 1, duration: animate ? duration() : 0 })
}

function addLayers(map: MapLibreMap) {
  map.addSource(SOURCE, {
    type: 'geojson', data: fleetPoints([]), cluster: true, clusterRadius: 44, clusterMaxZoom: CLUSTER_ZOOM,
    // The selection ring follows the vehicle into its cluster when the operator zooms out.
    clusterProperties: { selected: ['max', ['get', 'selected']] },
  })
  map.addLayer({
    id: 'fleet-selection', type: 'circle', source: SOURCE, filter: ['==', ['get', 'selected'], 1],
    paint: {
      'circle-radius': ['case', ['has', 'point_count'], 24, 14],
      'circle-color': '#2759ef', 'circle-opacity': 0.22, 'circle-stroke-width': 3, 'circle-stroke-color': '#234bdf',
    },
  })
  map.addLayer({
    id: 'fleet-clusters', type: 'circle', source: SOURCE, filter: ['has', 'point_count'],
    paint: { 'circle-radius': 19, 'circle-color': '#2444a0', 'circle-stroke-color': '#fff', 'circle-stroke-width': 2 },
  })
  map.addLayer({
    id: 'fleet-counts', type: 'symbol', source: SOURCE, filter: ['has', 'point_count'],
    layout: { 'text-field': ['to-string', ['get', 'point_count']], 'text-font': ['Noto Sans Regular'], 'text-size': 13, 'text-allow-overlap': true },
    paint: { 'text-color': '#fff' },
  })
  map.addLayer({
    id: 'fleet-vehicles', type: 'circle', source: SOURCE, filter: ['!', ['has', 'point_count']],
    paint: {
      'circle-radius': 8, 'circle-stroke-color': '#fff', 'circle-stroke-width': 2,
      'circle-color': ['match', ['get', 'status'],
        'matched', COLORS.matched, 'uncertain', COLORS.uncertain, 'offDuty', COLORS.offDuty, COLORS.unmatched],
    },
  })
}

function FleetMap({ vehicles, statuses, selectedId, onSelect, onUnavailable }: FleetMapProps) {
  const container = useRef<HTMLDivElement>(null)
  const map = useRef<MapLibreMap | null>(null)
  const [ready, setReady] = useState(false)
  const fitted = useRef(false)
  const focused = useRef<string | null>(null)
  useBasemap(map)

  const pick = useEffectEvent((ids: string[]) => {
    // At maximum zoom, repeated clicks cycle through vehicles sharing a position.
    const hits = new Set(ids)
    const available = vehicles.filter(v => hits.has(v.id)).map(v => v.id)
    if (available.length) onSelect(available[(available.indexOf(selectedId ?? '') + 1) % available.length])
  })

  useEffect(() => {
    const node = container.current!
    let instance: MapLibreMap
    try {
      instance = new MapLibreMap({ container: node, style: basemap(), attributionControl: { compact: true } })
    } catch {
      onUnavailable()
      return
    }
    map.current = instance
    const current = () => map.current === instance
    const timeout = window.setTimeout(onUnavailable, 15_000)
    instance.addControl(new NavigationControl({ showCompass: false }), 'top-right')
    instance.on('error', () => {
      if (current() && !instance.getStyle()?.layers?.length) onUnavailable()
    })
    instance.on('webglcontextlost', onUnavailable)
    instance.once('load', () => {
      if (!current()) return
      window.clearTimeout(timeout)
      addLayers(instance)
      setReady(true)
    })
    for (const layer of ['fleet-clusters', 'fleet-vehicles']) {
      instance.on('mouseenter', layer, () => { instance.getCanvas().style.cursor = 'pointer' })
      instance.on('mouseleave', layer, () => { instance.getCanvas().style.cursor = '' })
    }
    instance.on('click', 'fleet-vehicles', event => {
      pick((event.features ?? []).map(feature => feature.properties.id))
    })
    instance.on('click', 'fleet-clusters', async event => {
      const cluster = event.features?.[0]
      const source = instance.getSource<GeoJSONSource>(SOURCE)
      if (!source || cluster?.geometry.type !== 'Point') return
      const [lng, lat] = cluster.geometry.coordinates
      try {
        const zoom = await source.getClusterExpansionZoom(cluster.properties.cluster_id)
        if (current()) instance.easeTo({ center: [lng, lat], zoom, duration: duration() })
      } catch {
        // A refresh can replace the cluster while its expansion zoom is being calculated.
      }
    })
    return () => {
      map.current = null
      window.clearTimeout(timeout)
      instance.remove()
    }
  }, [onUnavailable])

  useEffect(() => {
    const instance = map.current
    if (!instance || !ready) return
    const source = instance.getSource<GeoJSONSource>(SOURCE)
    if (!source) return
    void source.setData(fleetPoints(vehicles, selectedId)).catch(() => {
      if (map.current === instance) onUnavailable()
    })
    if (!fitted.current && vehicles.length) {
      fit(instance, vehicles, false)
      fitted.current = true
    }
    if (selectedId !== focused.current) {
      const selected = vehicles.find(v => v.id === selectedId)
      if (selected) instance.easeTo({
        center: [selected.longitude, selected.latitude], zoom: Math.max(instance.getZoom(), CLUSTER_ZOOM + 1),
        duration: container.current?.clientWidth ? duration() : 0,
      })
      focused.current = selectedId
    }
  }, [ready, vehicles, selectedId, onUnavailable])

  return (
    <div className="fleet-map">
      <div className="fleet-canvas" ref={container} role="region" aria-label={t('Live vehicle map')} />
      {ready ? <button className="secondary fleet-fit" type="button" disabled={!vehicles.length}
        onClick={() => map.current && fit(map.current, vehicles, true)}>
        <Scan size={16} aria-hidden="true" />{t('Show all')}
      </button> : <span className="fleet-loading" role="status">{t('Loading the map…')}</span>}
      <div className="fleet-legend">
        {statuses.map(status => <span key={status}><i style={{ background: COLORS[status] }} />{matchLabel(status)}</span>)}
      </div>
    </div>
  )
}

// The list ticks every second. Rebuild the spatial index only when a report, filter or selection changes.
export default memo(FleetMap, (prev, next) =>
  prev.selectedId === next.selectedId && prev.onSelect === next.onSelect && prev.onUnavailable === next.onUnavailable &&
  prev.vehicles.length === next.vehicles.length && prev.vehicles.every((v, index) => v === next.vehicles[index]),
)
