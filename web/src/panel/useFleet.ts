import { useEffect, useRef, useState } from 'react'
import { AdminError, UnauthorizedError, type AdminApi, type AdminFleetSnapshot } from './adminApi'

type FleetState = {
  snapshot: AdminFleetSnapshot | null
  receivedAt: number
  refreshing: boolean
  error: 'denied' | 'offline' | null
}

function empty(): FleetState {
  return { snapshot: null, receivedAt: 0, refreshing: false, error: null }
}

export function accessLost(error: unknown) {
  return error instanceof UnauthorizedError || (error instanceof AdminError && (error.status === 403 || error.status === 404))
}

export function watchFleet(
  api: Pick<AdminApi, 'vehicles'>, feedId: string, notify: (state: FleetState) => void, onUnauthorized: () => void,
) {
  let state = empty()
  let pending: AbortController | null = null
  let timer: number
  let timeout: number

  function update(change: Partial<FleetState>) {
    state = { ...state, ...change }
    notify(state)
  }

  function cancel() {
    window.clearTimeout(timeout)
    pending?.abort()
    pending = null
  }

  function offline() {
    update({ error: state.error === 'denied' ? 'denied' : 'offline', refreshing: false })
  }

  async function refresh() {
    if (pending || document.hidden) return
    const request = new AbortController()
    pending = request
    update({ refreshing: true })
    timeout = window.setTimeout(() => {
      cancel()
      offline()
    }, 10_000)
    try {
      const snapshot = await api.vehicles(feedId, request.signal)
      if (request.signal.aborted) return
      update({ snapshot, receivedAt: performance.now(), refreshing: false, error: null })
    } catch (error) {
      if (request.signal.aborted) return
      if (accessLost(error)) {
        update({ ...empty(), error: 'denied' })
        if (error instanceof UnauthorizedError) onUnauthorized()
      } else offline()
    } finally {
      if (pending === request) {
        window.clearTimeout(timeout)
        pending = null
      }
    }
  }

  function visibilityChanged() {
    window.clearInterval(timer)
    if (document.hidden) {
      cancel()
      update({ refreshing: false })
      return
    }
    void refresh()
    timer = window.setInterval(refresh, 15_000)
  }

  function stop() {
    document.removeEventListener('visibilitychange', visibilityChanged)
    window.clearInterval(timer)
    cancel()
  }

  visibilityChanged()
  document.addEventListener('visibilitychange', visibilityChanged)
  return { refresh, stop }
}

export function useFleet(api: AdminApi, feedId: string, enabled: boolean, onUnauthorized: () => void, sourceVersion: number) {
  const scope = enabled ? feedId + ':' + sourceVersion : null
  const [state, setState] = useState(() => ({ scope, data: empty() }))
  const watcher = useRef<ReturnType<typeof watchFleet> | null>(null)
  if (state.scope !== scope) setState({ scope, data: empty() })

  useEffect(() => {
    if (!enabled) return
    const subscription = watchFleet(api, feedId, data => setState({ scope, data }), onUnauthorized)
    watcher.current = subscription
    return () => {
      watcher.current = null
      subscription.stop()
    }
  }, [api, feedId, enabled, onUnauthorized, scope])

  return { ...state.data, refresh: () => watcher.current?.refresh() }
}
