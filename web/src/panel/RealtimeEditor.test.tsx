import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { FleetSummary } from './RealtimeEditor'

it('shows active vehicles separately from matched and unmatched positions', () => {
  const html = renderToStaticMarkup(<FleetSummary active={12} matched={9} />)
  for (const part of ['>12<', '>9<', '>3<', '75%', 'Last 5 minutes']) expect(html).toContain(part)
})

it('does not imply a match rate when the agency has sent no positions', () => {
  const html = renderToStaticMarkup(<FleetSummary active={0} matched={0} />)
  expect(html).toContain('No vehicle positions')
  expect(html).not.toContain('%')
})

it('labels the private fleet and distinguishes waiting for data from an API failure', () => {
  const status = {
    revision: 'r1', lastAttemptAt: null, lastSuccessAt: null, nextAttemptAt: null, errorCode: null,
    stats: { total: 0, stale: 0, valid: 0, future: 0, matched: 0, uncertain: 0, unmatched: 0, offDuty: 0 }, hasSchedule: false,
  }
  const waiting = renderToStaticMarkup(<FleetSummary active={0} matched={0} source="agencyApi" status={{ ...status, state: 'waiting' }} />)
  expect(waiting).toContain('Agency vehicle API')
  expect(waiting).toContain('Waiting for the first vehicle update.')
  expect(waiting).not.toContain('GPS bridge')
  const failed = renderToStaticMarkup(<FleetSummary active={2} matched={1} source="agencyApi" status={{ ...status, state: 'error' }} />)
  expect(failed).toContain('The agency vehicle API could not be refreshed.')
  expect(failed).toContain('50%')
})

it('shows the active source fetch times even when the fleet list is closed', () => {
  const html = renderToStaticMarkup(<FleetSummary active={2} matched={1} source="agencyApi" status={{
    state: 'live', revision: 'r1', lastAttemptAt: '2026-12-18T13:34:00Z', lastSuccessAt: '2026-12-18T13:34:00Z',
    nextAttemptAt: null, errorCode: null, hasSchedule: false, stats: { total: 3, stale: 1, valid: 2, future: 0, matched: 1, uncertain: 1, unmatched: 0, offDuty: 0 },
  }} />)
  expect(html).toContain('Last successful fetch')
  expect(html).toContain('No published schedule')
  expect(html).toContain('1 stale')
})

it('keeps uncertain and off-duty vehicles apart from unmatched ones', () => {
  const html = renderToStaticMarkup(<FleetSummary active={20} matched={11} uncertain={4} unmatched={3} offDuty={2} source="agencyApi" />)
  for (const part of ['>20<', '>11<', '>4<', '>3<', '>2<', '55%', 'all active vehicles']) expect(html).toContain(part)
  const gps = renderToStaticMarkup(<FleetSummary active={12} matched={9} source="gps" />)
  for (const part of ['Uncertain', 'Off duty']) expect(gps).not.toContain(part)
})
