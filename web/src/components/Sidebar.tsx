import { useEffect, useState } from 'react'
import { ago, describeOp, deviceLabel, fieldValue, hlcClock } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { STEP_LABELS, type LedgerEntry, type Trip } from '../lib/types'
import { Badge, Button, Card, cx } from './ui'

const FIELD_NAMES: Record<string, string> = { fuelQty: 'Fuel quantity', driver: 'Assigned driver' }

export function ConflictCards({ trip }: { trip: Trip }) {
  const client = useClient()
  const s = useSync()
  if (!trip.conflicts.length) return null
  return (
    <div className="space-y-3">
      {trip.conflicts.map((c) => (
        <div key={c.id} className="rounded-xl border border-rose-300 bg-rose-50 p-4 dark:border-rose-900 dark:bg-rose-950/50">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone="rose">Conflict</Badge>
            <span className="text-sm font-semibold text-rose-900 dark:text-rose-200">{FIELD_NAMES[c.field] ?? c.field} was changed on two devices</span>
          </div>
          <p className="mt-1 text-xs text-rose-800/80 dark:text-rose-300/80">
            Two screens changed this at the same time. It matters too much to guess, so pick the one to keep. Both screens will follow your choice.
          </p>
          <div className="mt-3 grid gap-2 sm:grid-cols-2">
            {c.candidates.map((cand, i) => (
              <button
                key={i}
                onClick={() => client.emit('conflict.resolve', `trips/${trip.id}/conflicts`, { field: c.field, value: cand.value })}
                className="rounded-lg border border-rose-200 bg-white p-3 text-left transition hover:border-rose-500 dark:border-rose-900 dark:bg-slate-900"
              >
                <div className="text-xs text-slate-500">
                  From {deviceLabel(cand.by, s.devices, s.view)} at {hlcClock(cand.hlc)}
                </div>
                <div className="mt-0.5 font-mono text-base font-semibold">{fieldValue(c.field, cand.value)}</div>
                <div className="mt-1 text-xs font-medium text-rose-700 dark:text-rose-400">Keep this</div>
              </button>
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}

const statusBadge: Record<LedgerEntry['status'], { tone: 'slate' | 'amber' | 'green' | 'rose'; label: string }> = {
  intended: { tone: 'slate', label: 'Waiting to send' },
  sent: { tone: 'amber', label: 'Sent · no reply yet' },
  confirmed: { tone: 'green', label: 'Done' },
  failed: { tone: 'rose', label: 'Failed' },
}

function LedgerRow({ e }: { e: LedgerEntry }) {
  const client = useClient()
  const s = useSync()
  const [check, setCheck] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const b = statusBadge[e.status]
  const open = e.status === 'intended' || e.status === 'sent'

  const doCheck = async () => {
    setBusy(true)
    const r = await client.checkAction(e.key)
    setBusy(false)
    if (r === 'unreachable') setCheck('Can’t reach the depot right now. Try again when you’re online.')
    else if (r === null) setCheck('The depot never received this request, so retrying is safe.')
    else if (r.status === 'pending') setCheck('The depot has it and is working on it. No need to retry.')
    else setCheck(`The depot already ${r.status === 'confirmed' ? 'handled' : 'rejected'} it${r.error ? `: ${r.error}` : ''}. This screen will catch up in a moment.`)
  }

  return (
    <li className="py-2.5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium">
          {e.action === 'dispatch' ? 'Dispatch' : 'Notify driver'} <span className="font-mono">{e.tripId}</span>
        </span>
        <Badge tone={b.tone} dot>
          {b.label}
        </Badge>
        {e.retries > 0 && <span className="text-xs text-slate-400">retried {e.retries}×, sent once</span>}
      </div>
      <div className="mt-0.5 text-xs text-slate-500" title={`Request id (idempotency key): ${e.key}`}>
        from {deviceLabel(e.device, s.devices, s.view)} · {hlcClock(e.hlc)}
      </div>
      {e.status === 'confirmed' && e.result?.message && (
        <div className="mt-1 text-xs text-emerald-700 dark:text-emerald-400">
          {e.result.alreadyDispatched ? 'Another screen had already dispatched this trip, so it was not sent twice.' : `${e.result.message} · ${e.result.reference ?? ''}`}
        </div>
      )}
      {e.status === 'failed' && <div className="mt-1 text-xs text-rose-600">{e.error}</div>}
      {open && (
        <div className="mt-2 flex flex-wrap gap-2">
          <Button className="px-2 py-1 text-xs" onClick={doCheck} disabled={busy}>
            Check status
          </Button>
          <Button className="px-2 py-1 text-xs" onClick={() => void client.sendAction(e)} disabled={s.connection !== 'online'} title="Safe: the depot will never act on it twice">
            Retry
          </Button>
        </div>
      )}
      {check && open && <div className="mt-1.5 text-xs text-slate-600 dark:text-slate-300">{check}</div>}
    </li>
  )
}

export function LedgerList({ entries }: { entries: LedgerEntry[] }) {
  const sorted = [...entries].sort((a, b) => (a.hlc < b.hlc ? 1 : -1))
  return (
    <ul className="divide-y divide-slate-100 dark:divide-slate-800">
      {sorted.map((e) => (
        <LedgerRow key={e.key} e={e} />
      ))}
    </ul>
  )
}

export function LedgerPanel() {
  const s = useSync()
  const entries = Object.values(s.view.ledger)
  return (
    <Card title="Sent to the depot">
      {entries.length ? <LedgerList entries={entries} /> : <p className="text-sm text-slate-500">Nothing sent yet. Dispatches and driver messages show up here, on every screen.</p>}
    </Card>
  )
}

export function SetAsidePanel() {
  const client = useClient()
  const s = useSync()
  if (!s.setAside.length) return null
  const perm = s.setAside.filter((x) => x.result.code === 'permission').length
  return (
    <Card
      title={<span className="text-amber-700 dark:text-amber-400">Changes not applied · {s.setAside.length}</span>}
      actions={
        <Button variant="ghost" className="px-2 py-0.5 text-xs" onClick={() => client.dismissSetAside()}>
          Dismiss all
        </Button>
      }
    >
      {perm > 0 && <p className="mb-2 text-xs text-slate-600 dark:text-slate-300">{perm} change(s) couldn't be applied because your role changed while you were offline. Nothing was lost; they are listed here.</p>}
      <ul className="space-y-2">
        {s.setAside.map((x) => (
          <li key={x.opId} className="rounded-lg bg-amber-50 p-2 text-xs dark:bg-amber-950/40">
            <div className="flex items-start gap-2">
              <div className="flex-1">
                <div className="font-medium text-slate-800 dark:text-slate-100">{describeOp(x.op)}</div>
                <div className="text-amber-800 dark:text-amber-300">{x.result.reason}</div>
              </div>
              <button className="text-slate-400 hover:text-slate-700" onClick={() => client.dismissSetAside(x.opId)} aria-label="Dismiss">
                ✕
              </button>
            </div>
          </li>
        ))}
      </ul>
    </Card>
  )
}

export function DevicesPanel() {
  const client = useClient()
  const s = useSync()
  const [, tick] = useState(0)
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 5000)
    return () => clearInterval(t)
  }, [])
  return (
    <Card title="Your devices">
      <ul className="space-y-2">
        {s.devices.map((d) => {
          const ui = s.view.devices[d.id]?.ui
          const me = d.id === client.identity.deviceId
          const online = me ? s.connection === 'online' : d.online
          return (
            <li key={d.id} className="flex items-start gap-2 text-sm">
              <span className={cx('mt-1.5 h-2 w-2 shrink-0 rounded-full', online ? 'bg-emerald-500' : 'bg-slate-300 dark:bg-slate-600')} />
              <div className="min-w-0">
                <div className="font-medium">
                  {d.label || d.id} {me && <span className="text-xs font-normal text-slate-400">(this device)</span>}
                </div>
                <div className="truncate text-xs text-slate-500">
                  {online ? 'online' : `offline · last seen ${ago(Date.now() - Date.parse(d.lastSeenAt))} ago`}
                  {ui?.view === 'trip' && ui.tripId ? ` · on ${ui.tripId}${ui.step ? `, ${STEP_LABELS[ui.step].toLowerCase()}` : ''}` : ui?.view === 'timeline' ? ' · looking at history' : ''}
                </div>
              </div>
            </li>
          )
        })}
        {s.devices.length === 1 && <li className="text-xs text-slate-500">Only this screen so far. Press “Use another device” to add one.</li>}
        {!s.devices.length && <li className="text-sm text-slate-500">Connect to see your other devices.</li>}
      </ul>
    </Card>
  )
}
