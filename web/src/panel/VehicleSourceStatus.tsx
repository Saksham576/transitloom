import { locale, t } from '../i18n'
import type { VehicleSourceReport, VehicleSourceStatus } from './adminApi'
import { matchLabel, matchStatuses } from './fleet'
import { connectionLabel, sourceProblem } from './vehicleSource'

function FetchTime({ value }: { value: string | null }) {
  if (!value) return <span>—</span>
  const date = new Date(value)
  return <time dateTime={value}>{date.toLocaleString(locale(), { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' })}</time>
}

function ReportNotes({ report }: { report: VehicleSourceReport }) {
  const { total, stale, future } = report.stats
  return <>
    {!total && <p>{t('The agency API returned an empty list.')}</p>}
    {stale + future > 0 && <p className="check-warning">{t('Skipped {stale} stale and {future} future positions.', { stale, future })}</p>}
    {!report.hasSchedule && <p className="check-warning">{t('No published schedule. Vehicles appear without trip matches.')}</p>}
  </>
}

export function TestReport({ report }: { report: VehicleSourceReport }) {
  return <div className="source-report" role="status">
    <strong className="form-ok">{t('Connection test passed')}</strong>
    <dl>
      <div><dt>{t('Received')}</dt><dd>{report.stats.total}</dd></div>
      <div><dt>{t('Usable')}</dt><dd>{report.stats.valid}</dd></div>
    </dl>
    <dl className="source-decisions">
      {matchStatuses('agencyApi').map(status => <div key={status}><dt>{matchLabel(status)}</dt><dd>{report.stats[status]}</dd></div>)}
    </dl>
    <p>{t('This is a first measurement. Vehicles that send no trip ID may stay uncertain.')}</p>
    {report.hasSchedule && <p>{t('Published schedule available.')}</p>}
    <ReportNotes report={report} />
  </div>
}

export function SourceHealth({ status, active }: { status: VehicleSourceStatus; active: number }) {
  const { state, lastSuccessAt, lastAttemptAt, nextAttemptAt, errorCode } = status
  const failed = state === 'error'
  return <div className="source-health">
    <div className="source-times">
      <span className={`badge ${failed ? 'badge-bad' : state === 'live' ? 'badge-ok' : 'badge-warning'}`}>{connectionLabel(state)}</span>
      <span>{t('Last successful fetch')} <FetchTime value={lastSuccessAt} /></span>
      <span>{t('Last attempt')} <FetchTime value={lastAttemptAt} /></span>
      {nextAttemptAt && <span>{t('Next attempt')} <FetchTime value={nextAttemptAt} /></span>}
    </div>
    {failed && <p className="form-error" role="status">
      {sourceProblem(errorCode)} {!nextAttemptAt && ['unauthorized', 'forbidden', 'credentialUnavailable', 'invalidSource'].includes(errorCode ?? '') && t('Polling paused. Save the corrected settings to resume.')}
      {' '}{active > 0 && t('Showing the last successful update.')}
    </p>}
    {(state === 'live' || errorCode === 'noCurrentPositions') && <ReportNotes report={status} />}
  </div>
}
