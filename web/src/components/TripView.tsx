import { useActorRef, useSelector } from '@xstate/react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { wizardMachine } from '../machines/wizard'
import { DEPOTS, DRIVERS, PLACE_NAMES, TANKERS, depotTown, tankerCapacity } from '../lib/catalog'
import { clock, deviceLabel, hlcClock, litres } from '../lib/format'
import { newId } from '../lib/identity'
import { useClient, useSync } from '../lib/useSync'
import { activeStops, num, STEP_LABELS, STEPS, str, type Op, type Step, type Trip } from '../lib/types'
import { LiveTracking } from './LiveTracking'
import { RouteMap } from './RouteMap'
import { ConflictCards, LedgerList } from './Sidebar'
import { Badge, Button, Card, cx, inputClass, Label, PendingDot } from './ui'

export interface Drafts {
  stop: string
  fuel: string
  setStop: (v: string) => void
  setFuel: (v: string) => void
}

const pendingFor = (pending: Op[], path: string) => pending.some((o) => o.path === path)

export function TripView({ trip, drafts, onBack }: { trip: Trip; drafts: Drafts; onBack: () => void }) {
  const client = useClient()
  const s = useSync()
  const path = `trips/${trip.id}`

  // The workflow machine is restored at the synced step, and guarded by the
  // same Go engine (WASM) that the server uses to validate transitions.
  const machine = useMemo(
    () =>
      wizardMachine.provide({
        guards: { canMove: (_, p) => client.wouldApply('step.set', `${path}/step`, p).status !== 'rejected' },
        actions: { commitStep: (_, p) => void client.emit('step.set', `${path}/step`, p) },
      }),
    [client, path],
  )
  const actor = useActorRef(machine, {
    input: { tripId: trip.id },
    snapshot: machine.resolveState({ value: trip.step, context: { tripId: trip.id } }),
  })
  const step = useSelector(actor, (snap) => snap.value as Step)
  useEffect(() => {
    if (trip.step !== step) actor.send({ type: `SYNC.${trip.step}` })
  }, [trip.step, step, actor])

  const move = (dir: 'NEXT' | 'BACK') => {
    const i = STEPS.indexOf(step)
    const to = STEPS[dir === 'NEXT' ? i + 1 : i - 1]
    const r = client.wouldApply('step.set', `${path}/step`, { from: step, to })
    if (r.status === 'rejected') client.toast(r.reason ?? 'Not yet', 'warn')
    else actor.send({ type: dir })
  }

  const idx = STEPS.indexOf(step)
  const dispatched = trip.status === 'dispatched'

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" onClick={onBack} aria-label="Back to trips">
          ←
        </Button>
        <div>
          <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-white">
            Trip plan <span className="ml-1 rounded-md bg-slate-100 px-1.5 py-0.5 font-mono text-base font-semibold text-slate-700 dark:bg-slate-800 dark:text-slate-200">{trip.id}</span>
          </h1>
          <p className="text-sm text-slate-500">{trip.name}</p>
        </div>
        <div className="ml-auto text-right text-xs text-slate-500">
          {s.lastSavedAt ? <>Saved on this device · {clock(s.lastSavedAt)}</> : <>Created {hlcClock(trip.createdHlc)}</>}
        </div>
      </div>

      <div className="rounded-2xl border border-slate-200/80 bg-white px-5 py-4 shadow-card dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-3 flex items-center justify-between text-xs font-medium text-slate-500">
          <span>
            Step {idx + 1} of {STEPS.length} · <span className="text-slate-900 dark:text-white">{STEP_LABELS[step]}</span>
          </span>
          {dispatched && <Badge tone="green">Dispatched</Badge>}
        </div>
        <ol className="flex items-start">
          {STEPS.map((st, i) => {
            const isDone = i < idx || dispatched
            const isNow = i === idx && !dispatched
            return (
              <li key={st} className="relative flex min-w-0 flex-1 flex-col items-center text-center">
                {i > 0 && <span className={cx('absolute right-1/2 top-3.5 h-0.5 w-full', i <= idx || dispatched ? 'bg-emerald-400' : 'bg-slate-200 dark:bg-slate-700')} aria-hidden />}
                <span
                  className={cx(
                    'relative z-10 flex h-7 w-7 items-center justify-center rounded-full text-xs font-bold',
                    isDone ? 'bg-emerald-500 text-white' : isNow ? 'bg-brand-600 text-white ring-4 ring-brand-100 dark:ring-brand-900' : 'border-2 border-slate-200 bg-white text-slate-400 dark:border-slate-700 dark:bg-slate-900',
                  )}
                >
                  {isDone ? '✓' : i + 1}
                </span>
                <span className={cx('mt-1.5 w-full truncate px-0.5 text-[11px]', isNow ? 'font-semibold text-brand-700 dark:text-brand-300' : isDone ? 'text-slate-600 dark:text-slate-300' : 'text-slate-400')}>{STEP_LABELS[st]}</span>
              </li>
            )
          })}
        </ol>
      </div>

      <ConflictCards trip={trip} />

      <Card>
        {step === 'tanker' && <TankerStep trip={trip} />}
        {step === 'driver' && <DriverStep trip={trip} />}
        {step === 'route' && <RouteStep trip={trip} drafts={drafts} />}
        {step === 'review' && <ReviewStep trip={trip} />}
        {step === 'dispatch' && <DispatchStep trip={trip} />}
        {!dispatched && (
          <div className="mt-6 flex justify-between border-t border-slate-100 pt-4 dark:border-slate-800">
            <Button onClick={() => move('BACK')} disabled={idx === 0}>
              Back
            </Button>
            {idx < STEPS.length - 1 && (
              <Button variant="primary" onClick={() => move('NEXT')}>
                Continue to {STEP_LABELS[STEPS[idx + 1]].toLowerCase()}
              </Button>
            )}
          </div>
        )}
      </Card>
    </div>
  )
}

function ImportantHint() {
  return (
    <span title="If two screens change this at the same time, you’ll be asked which one to keep.">
      <Badge tone="rose">🔒 both screens must agree</Badge>
    </span>
  )
}

function TankerStep({ trip }: { trip: Trip }) {
  const client = useClient()
  const s = useSync()
  const current = str(trip, 'tanker')
  const pending = pendingFor(s.pending, `trips/${trip.id}/tanker`)
  return (
    <div>
      <Label hint={pending ? 'saved here, not synced yet' : undefined}>Pick a tanker</Label>
      <div className="grid gap-2 sm:grid-cols-2">
        {TANKERS.map((t) => (
          <button
            key={t.id}
            onClick={() => client.emit('field.set', `trips/${trip.id}/tanker`, t.id)}
            className={cx(
              'rounded-lg border p-3 text-left transition',
              current === t.id ? 'border-brand-500 bg-brand-50 ring-2 ring-brand-500/20 dark:bg-brand-950' : 'border-slate-200 hover:border-slate-400 dark:border-slate-700',
            )}
          >
            <div className="flex items-center gap-2 font-mono text-sm font-semibold">
              {t.id} {current === t.id && pending && <PendingDot />}
            </div>
            <div className="text-xs text-slate-500">
              {t.kind} · {litres(t.capacity)}
            </div>
          </button>
        ))}
      </div>
    </div>
  )
}

function DriverStep({ trip }: { trip: Trip }) {
  const client = useClient()
  const s = useSync()
  const current = str(trip, 'driver')
  const pending = pendingFor(s.pending, `trips/${trip.id}/driver`)
  return (
    <div>
      <Label hint={<ImportantHint />}>Pick a driver</Label>
      <div className="grid gap-2 sm:grid-cols-2">
        {DRIVERS.map((d) => (
          <button
            key={d.name}
            onClick={() => client.emit('field.set', `trips/${trip.id}/driver`, d.name, trip.fields.driver?.hlc ?? '')}
            className={cx(
              'rounded-lg border p-3 text-left transition',
              current === d.name ? 'border-brand-500 bg-brand-50 ring-2 ring-brand-500/20 dark:bg-brand-950' : 'border-slate-200 hover:border-slate-400 dark:border-slate-700',
            )}
          >
            <div className="flex items-center gap-2 text-sm font-semibold">
              {d.name} {current === d.name && pending && <PendingDot />}
            </div>
            <div className="text-xs text-slate-500">
              {d.licence} · based in {d.base}
            </div>
          </button>
        ))}
      </div>
    </div>
  )
}

function RouteStep({ trip, drafts }: { trip: Trip; drafts: Drafts }) {
  const client = useClient()
  const s = useSync()
  const stops = activeStops(trip)
  const pendingStopIds = new Set(
    s.pending.filter((o) => o.path === `trips/${trip.id}/stops`).map((o) => (o.value as { id: string }).id),
  )
  const fuel = num(trip, 'fuelQty')
  const fuelPending = pendingFor(s.pending, `trips/${trip.id}/fuelQty`)
  const cap = tankerCapacity(str(trip, 'tanker'))
  const depot = str(trip, 'depot')
  const depotPending = pendingFor(s.pending, `trips/${trip.id}/depot`)

  const addStop = (picked?: string) => {
    const name = (picked ?? drafts.stop).trim()
    if (!name) return
    const order = stops.reduce((m, st) => Math.max(m, st.order), 0) + 1
    const r = client.emit('stop.add', `trips/${trip.id}/stops`, { id: newId('s'), name, order })
    if (r.status !== 'rejected') drafts.setStop('')
  }
  // Tap-to-add places: the browser's own suggestion list (datalist) is
  // unreliable on tablets and phones, so show the places as buttons too.
  const typed = drafts.stop.trim().toLowerCase()
  const suggestions = PLACE_NAMES.filter((p) => !stops.some((st) => st.name === p) && (!typed || p.toLowerCase().startsWith(typed)))
  const swap = (i: number, j: number) => {
    const a = stops[i]
    const b = stops[j]
    client.emit('stop.add', `trips/${trip.id}/stops`, { id: a.id, name: a.name, order: b.order })
    client.emit('stop.add', `trips/${trip.id}/stops`, { id: b.id, name: b.name, order: a.order === b.order ? a.order + 1 : a.order })
  }
  const saveFuel = () => {
    const n = Number(drafts.fuel.replace(/[,\s]/g, ''))
    if (!drafts.fuel.trim() || !Number.isFinite(n)) return
    const r = client.emit('field.set', `trips/${trip.id}/fuelQty`, Math.round(n), trip.fields.fuelQty?.hlc ?? '')
    if (r.status !== 'rejected') drafts.setFuel('')
  }

  return (
    <div className="grid gap-5 md:grid-cols-2">
      <div className="space-y-5">
        <div>
          <Label hint={depotPending ? 'saved here, not synced yet' : undefined}>Starts from</Label>
          <div className="mb-4 flex items-center gap-2 rounded-lg border border-slate-300 bg-slate-50 px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-800/60">
            <span aria-hidden>🏭</span>
            <span className="text-xs text-slate-500">Depot</span>
            <select
              aria-label="Depot"
              className="min-w-0 flex-1 bg-transparent font-medium outline-none"
              value={depot}
              onChange={(e) => client.emit('field.set', `trips/${trip.id}/depot`, e.target.value)}
            >
              {!depot && <option value="">Choose a depot…</option>}
              {DEPOTS.map((d) => (
                <option key={d.name} value={d.name}>
                  {d.name} ({d.town})
                </option>
              ))}
            </select>
          </div>
          <Label hint={stops.length < 1 ? 'add at least one' : undefined}>Deliver to</Label>
          <ol className="space-y-1.5">
            {stops.map((st, i) => (
              <li key={st.id} className={cx('flex items-center gap-2 rounded-lg border px-3 py-2 text-sm', pendingStopIds.has(st.id) ? 'border-amber-300 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/40' : 'border-slate-200 dark:border-slate-700')}>
                <span className="w-5 font-mono text-xs text-slate-400">{i + 1}</span>
                <span className="flex-1 font-medium">{st.name}</span>
                {pendingStopIds.has(st.id) && <span className="text-xs text-amber-700 dark:text-amber-400">unsaved</span>}
                <button className="px-1 text-slate-400 hover:text-slate-700 disabled:opacity-20" disabled={i === 0} onClick={() => swap(i, i - 1)} aria-label="Move up">
                  ↑
                </button>
                <button className="px-1 text-slate-400 hover:text-slate-700 disabled:opacity-20" disabled={i === stops.length - 1} onClick={() => swap(i, i + 1)} aria-label="Move down">
                  ↓
                </button>
                <button className="px-1 text-slate-400 hover:text-rose-600" onClick={() => client.emit('stop.remove', `trips/${trip.id}/stops`, { id: st.id })} aria-label={`Remove ${st.name}`}>
                  ✕
                </button>
              </li>
            ))}
          </ol>
          <form
            className="mt-2 flex gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              addStop()
            }}
          >
            <input className={inputClass} list="places" placeholder="Add a stop (e.g. Ibri)" aria-label="Add a delivery stop" value={drafts.stop} onChange={(e) => drafts.setStop(e.target.value)} maxLength={60} />
            <datalist id="places">
              {PLACE_NAMES.map((p) => (
                <option key={p} value={p} />
              ))}
            </datalist>
            <Button type="submit" disabled={!drafts.stop.trim()}>
              Add
            </Button>
          </form>
          {drafts.stop.trim() && <p className="mt-1 text-xs text-amber-600">Not added yet. Your other screens can already see what you’re typing.</p>}
          {suggestions.length > 0 && (
            <div className="mt-2">
              <div className="mb-1 text-xs text-slate-500">Tap a place to add it:</div>
              <div className="flex flex-wrap gap-1.5">
                {suggestions.map((p) => (
                  <button
                    key={p}
                    type="button"
                    onClick={() => addStop(p)}
                    className="rounded-full border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 transition hover:border-brand-500 hover:bg-brand-50 active:bg-brand-100 dark:border-slate-600 dark:bg-slate-800 dark:text-slate-200 dark:hover:bg-brand-950"
                  >
                    + {p}
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>

        <div>
          <Label hint={<ImportantHint />}>Fuel quantity</Label>
          <div className="mb-2 flex items-center gap-2 text-sm">
            <span className="text-slate-500">Current:</span>
            <span className="font-mono font-semibold">{fuel ? litres(fuel) : '—'}</span>
            {fuelPending && <PendingDot />}
            {fuel > cap && <Badge tone="amber">over tanker capacity ({litres(cap)})</Badge>}
            {trip.fields.fuelQty && <span className="text-xs text-slate-400">by {deviceLabel(trip.fields.fuelQty.by, s.devices, s.view)}</span>}
          </div>
          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              saveFuel()
            }}
          >
            <input className={inputClass} inputMode="numeric" placeholder="Litres, e.g. 28500" value={drafts.fuel} onChange={(e) => drafts.setFuel(e.target.value)} />
            <Button type="submit" variant={drafts.fuel.trim() ? 'primary' : 'secondary'} disabled={!drafts.fuel.trim()}>
              Save
            </Button>
          </form>
          {drafts.fuel.trim() && <p className="mt-1 text-xs text-amber-600">Not saved yet. Press Enter or Save.</p>}
        </div>
      </div>
      <div>
        <Label>Route</Label>
        <RouteMap depot={depot ? { name: depot, town: depotTown(depot) } : undefined} stops={stops.map((st) => ({ id: st.id, name: st.name, pending: pendingStopIds.has(st.id) }))} draft={drafts.stop} />
      </div>
    </div>
  )
}

function ReviewStep({ trip }: { trip: Trip }) {
  const client = useClient()
  const s = useSync()
  const remote = str(trip, 'notes')
  const [notes, setNotes] = useState(remote)
  const editing = useRef(false)
  const timer = useRef<number>()
  useEffect(() => {
    if (!editing.current) setNotes(remote)
  }, [remote])

  const stops = activeStops(trip)
  const rows: [string, string][] = [
    ['Tanker', str(trip, 'tanker')],
    ['Driver', str(trip, 'driver')],
    ['Route', [str(trip, 'depot') || '(no depot)', ...stops.map((x) => x.name)].join(' → ')],
    ['Fuel', litres(num(trip, 'fuelQty'))],
  ]
  return (
    <div className="space-y-4">
      <dl className="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-[8rem_1fr]">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-slate-500">{k}</dt>
            <dd className="font-medium">{v || '—'}</dd>
          </div>
        ))}
      </dl>
      <div>
        <Label hint={pendingFor(s.pending, `trips/${trip.id}/notes`) ? 'saved here, not synced yet' : 'saves as you type'}>Notes for the driver</Label>
        <textarea
          className={cx(inputClass, 'min-h-24')}
          value={notes}
          maxLength={500}
          onFocus={() => (editing.current = true)}
          onBlur={() => (editing.current = false)}
          onChange={(e) => {
            const v = e.target.value
            setNotes(v)
            window.clearTimeout(timer.current)
            timer.current = window.setTimeout(() => client.emit('field.set', `trips/${trip.id}/notes`, v), 500)
          }}
          placeholder="Gate code, site contact, unloading window…"
        />
      </div>
    </div>
  )
}

function DispatchStep({ trip }: { trip: Trip }) {
  const client = useClient()
  const s = useSync()
  const entries = Object.values(s.view.ledger).filter((e) => e.tripId === trip.id)
  const inFlight = entries.some((e) => e.action === 'dispatch' && (e.status === 'intended' || e.status === 'sent'))
  return (
    <div className="space-y-4">
      {trip.status === 'dispatched' ? (
        <div className="rounded-lg bg-emerald-50 p-4 text-sm text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300">
          <div className="font-semibold">Trip dispatched</div>
          <div className="text-xs opacity-80" title={`Request id: ${trip.dispatchKey}`}>The depot has the plan. It is now locked.</div>
        </div>
      ) : (
        <p className="text-sm text-slate-600 dark:text-slate-300">
          Dispatch sends the plan to the depot. If the connection drops halfway, retry from any screen: the depot will only ever get it once.
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button variant="primary" disabled={trip.status === 'dispatched' || inFlight || trip.conflicts.length > 0} onClick={() => client.runAction('dispatch', trip.id)}>
          Dispatch {trip.id}
        </Button>
        <Button onClick={() => client.runAction('notify_driver', trip.id)} disabled={!str(trip, 'driver')}>
          Notify driver
        </Button>
      </div>
      {trip.conflicts.length > 0 && trip.status !== 'dispatched' && (
        <p className="text-sm font-medium text-rose-700 dark:text-rose-400">Choose a value in the red box above first. Nothing is sent while two screens disagree.</p>
      )}
      {entries.length > 0 && <LedgerList entries={entries} />}
      {trip.status === 'dispatched' && <LiveTracking trip={trip} />}
    </div>
  )
}
