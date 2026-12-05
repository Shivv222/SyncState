import { useEffect, useMemo, useState } from 'react'
import { describeOp, deviceLabel, fieldValue, litres } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { activeStops, num, STEP_LABELS, str, type ServerEvent, type State } from '../lib/types'
import { Badge, Button, Card, cx } from './ui'

/**
 * Session rewind: every change is an event, so the WASM engine can rebuild
 * the exact state after any one of them.
 */
export function Timeline() {
  const client = useClient()
  const s = useSync()
  const [data, setData] = useState<{ events: ServerEvent[]; frames: State[] } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [showUI, setShowUI] = useState(false)
  const [pos, setPos] = useState(0)
  const [playing, setPlaying] = useState(false)
  const [tripId, setTripId] = useState<string>('')

  const load = () => {
    setError(null)
    client
      .loadTimeline()
      .then((d) => {
        setData(d)
        setPos(Number.MAX_SAFE_INTEGER)
      })
      .catch(() => setError('The timeline is read from the server; reconnect to load it.'))
  }
  useEffect(load, [client])

  // Indices of the events shown on the slider (UI-position events are noisy).
  const idx = useMemo(() => (data ? data.events.map((e, i) => [e, i] as const).filter(([e]) => showUI || e.op.kind !== 'ui.set').map(([, i]) => i) : []), [data, showUI])
  const at = Math.min(pos, idx.length - 1)
  const frame = data && at >= 0 ? data.frames[idx[at]] : null
  const ev = data && at >= 0 ? data.events[idx[at]] : null

  useEffect(() => {
    if (!playing) return
    const t = setInterval(() => setPos((p) => (p + 1 >= idx.length ? (setPlaying(false), p) : p + 1)), 350)
    return () => clearInterval(t)
  }, [playing, idx.length])

  const trips = frame ? Object.keys(frame.trips) : []
  const selected = frame?.trips[tripId] ?? (trips.length ? frame!.trips[ev?.op.path.split('/')[1] ?? ''] ?? frame!.trips[trips[trips.length - 1]] : undefined)

  if (error) return <Card title="Session timeline"><p className="text-sm text-slate-500">{error}</p><Button className="mt-3" onClick={load}>Retry</Button></Card>
  if (!data) return <Card title="Session timeline"><p className="text-sm text-slate-500">Loading events…</p></Card>
  if (!idx.length) return <Card title="Session timeline"><p className="text-sm text-slate-500">No events yet.</p></Card>

  const window5 = idx.slice(Math.max(0, at - 4), at + 1).map((i) => data.events[i]).reverse()

  return (
    <div className="space-y-4">
      <Card
        title="Session timeline"
        actions={
          <div className="flex items-center gap-2">
            <label className="flex items-center gap-1 text-xs text-slate-500">
              <input type="checkbox" checked={showUI} onChange={(e) => setShowUI(e.target.checked)} /> UI events
            </label>
            <Button variant="ghost" className="px-2 py-0.5 text-xs" onClick={load}>
              Reload
            </Button>
          </div>
        }
      >
        <div className="flex items-center gap-3">
          <Button
            variant="primary"
            className="w-20"
            onClick={() => {
              if (at >= idx.length - 1) setPos(0)
              setPlaying(!playing)
            }}
          >
            {playing ? 'Pause' : 'Play'}
          </Button>
          <input type="range" min={0} max={idx.length - 1} value={at} onChange={(e) => (setPlaying(false), setPos(Number(e.target.value)))} className="flex-1 accent-brand-600" aria-label="Rewind position" />
          <span className="w-20 text-right font-mono text-xs text-slate-500">
            {at + 1}/{idx.length}
          </span>
        </div>
        {ev && (
          <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
            <span className="font-mono text-xs text-slate-500">{new Date(ev.at).toLocaleTimeString('en-GB')}</span>
            <Badge tone={ev.result.status === 'rejected' ? 'rose' : ev.result.status === 'conflict' ? 'amber' : 'green'}>{ev.result.status}</Badge>
            <span className="font-medium">{describeOp(ev.op)}</span>
            <span className="text-slate-500">on {deviceLabel(ev.op.deviceId, s.devices, s.view)}</span>
          </div>
        )}
      </Card>

      <div className="grid gap-4 md:grid-cols-2">
        <Card
          title="State rebuilt at this point"
          actions={
            trips.length > 1 && (
              <select className="rounded border border-slate-300 bg-transparent px-1 text-xs dark:border-slate-700" value={selected?.id ?? ''} onChange={(e) => setTripId(e.target.value)}>
                {trips.map((t) => (
                  <option key={t}>{t}</option>
                ))}
              </select>
            )
          }
        >
          {selected ? (
            <dl className="grid grid-cols-[6rem_1fr] gap-y-1.5 text-sm">
              <dt className="text-slate-500">Trip</dt>
              <dd className="font-mono font-semibold">{selected.id}</dd>
              <dt className="text-slate-500">Step</dt>
              <dd>{selected.status === 'dispatched' ? <Badge tone="green">Dispatched</Badge> : STEP_LABELS[selected.step]}</dd>
              <dt className="text-slate-500">Tanker</dt>
              <dd>{str(selected, 'tanker') || '—'}</dd>
              <dt className="text-slate-500">Driver</dt>
              <dd>{str(selected, 'driver') || '—'}</dd>
              <dt className="text-slate-500">Stops</dt>
              <dd>{activeStops(selected).map((x) => x.name).join(' → ') || '—'}</dd>
              <dt className="text-slate-500">Fuel</dt>
              <dd>{num(selected, 'fuelQty') ? litres(num(selected, 'fuelQty')) : '—'}</dd>
              <dt className="text-slate-500">Conflicts</dt>
              <dd>
                {selected.conflicts.length
                  ? selected.conflicts.map((c) => `${c.field}: ${c.candidates.map((x) => fieldValue(c.field, x.value)).join(' vs ')}`).join('; ')
                  : 'none'}
              </dd>
            </dl>
          ) : (
            <p className="text-sm text-slate-500">No trip exists yet at this point.</p>
          )}
        </Card>
        <Card title="Events around here">
          <ol className="space-y-1.5">
            {window5.map((e, i) => (
              <li key={e.seq} className={cx('flex gap-2 text-xs', i === 0 ? 'font-semibold text-slate-900 dark:text-white' : 'text-slate-500')}>
                <span className="w-10 shrink-0 font-mono">#{e.seq}</span>
                <span className="flex-1">
                  {describeOp(e.op)}
                  {e.result.status === 'rejected' && <span className="text-rose-500"> · rejected: {e.result.reason}</span>}
                </span>
                <span className="shrink-0">{deviceLabel(e.op.deviceId, s.devices, s.view)}</span>
              </li>
            ))}
          </ol>
        </Card>
      </div>
    </div>
  )
}
