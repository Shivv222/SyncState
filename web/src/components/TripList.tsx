import { useState } from 'react'
import { hlcClock } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { activeStops, STEP_LABELS, STEPS, str, type Trip } from '../lib/types'
import { Badge, Button, Card, inputClass, PendingDot } from './ui'
import { newId } from '../lib/identity'
import { DEFAULT_DEPOT } from '../lib/catalog'

function StepDots({ trip }: { trip: Trip }) {
  const at = STEPS.indexOf(trip.step)
  return (
    <div className="flex gap-1">
      {STEPS.map((s, i) => (
        <span
          key={s}
          title={STEP_LABELS[s]}
          className={
            i < at || trip.status === 'dispatched'
              ? 'h-1.5 w-6 rounded-full bg-emerald-500'
              : i === at
                ? 'h-1.5 w-6 rounded-full bg-brand-500'
                : 'h-1.5 w-6 rounded-full bg-slate-200 dark:bg-slate-700'
          }
        />
      ))}
    </div>
  )
}

/** A trip already at step 3, so visitors can jump to the interesting part. */
function loadSample(client: ReturnType<typeof useClient>): string | null {
  const id = `TRP-${2000 + Math.floor(Math.random() * 8000)}`
  const p = `trips/${id}`
  const ok = (r: { status: string }) => r.status !== 'rejected'
  if (!ok(client.emit('trip.create', p, { name: 'Sample: Sohar → Nizwa diesel run', depot: DEFAULT_DEPOT }))) return null
  client.emit('field.set', `${p}/tanker`, 'OM-4471')
  client.emit('step.set', `${p}/step`, { from: 'tanker', to: 'driver' })
  client.emit('field.set', `${p}/driver`, 'R. Al-Harthy', '')
  client.emit('step.set', `${p}/step`, { from: 'driver', to: 'route' })
  client.emit('stop.add', `${p}/stops`, { id: newId('s'), name: 'Nizwa', order: 1 })
  client.emit('field.set', `${p}/fuelQty`, 28500, '')
  return id
}

const FEATURES = [
  { icon: '⇄', title: 'Switch devices', text: 'Start on a laptop, carry on from your phone, exactly where you were.' },
  { icon: '📶', title: 'Lose the internet', text: 'Keep working. Everything goes through when you’re back.' },
  { icon: '🛡️', title: 'Never send twice', text: 'Retry a dispatch as often as you like. The depot gets it once.' },
]

function Welcome({ onSample, onShare }: { onSample: () => void; onShare: () => void }) {
  return (
    <section className="overflow-hidden rounded-2xl border border-slate-200/80 bg-white shadow-card dark:border-slate-800 dark:bg-slate-900">
      <div className="h-1.5 bg-gradient-to-r from-brand-700 to-brand-400" />
      <div className="p-6">
        <p className="text-xs font-semibold uppercase tracking-wider text-brand-600 dark:text-brand-400">Fuel dispatch · demo</p>
        <h1 className="mt-1 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">Plan a fuel delivery that follows you between devices</h1>
        <p className="mt-1.5 text-sm text-slate-500 dark:text-slate-400">Nothing here is real, so break things freely.</p>
        <ul className="mt-5 grid gap-4 sm:grid-cols-3">
          {FEATURES.map((f) => (
            <li key={f.title} className="flex gap-3">
              <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-brand-50 text-base text-brand-700 dark:bg-brand-950 dark:text-brand-300" aria-hidden>
                {f.icon}
              </span>
              <div>
                <div className="text-sm font-semibold text-slate-900 dark:text-white">{f.title}</div>
                <div className="text-xs leading-relaxed text-slate-500 dark:text-slate-400">{f.text}</div>
              </div>
            </li>
          ))}
        </ul>
        <div className="mt-6 flex flex-wrap gap-2">
          <Button variant="primary" onClick={onSample}>
            Load a sample trip
          </Button>
          <Button onClick={onShare}>📱 Use another device</Button>
        </div>
      </div>
    </section>
  )
}

export function TripList({ onOpen, onShare }: { onOpen: (id: string) => void; onShare: () => void }) {
  const s = useSync()
  const client = useClient()
  const [name, setName] = useState('')
  const trips = Object.values(s.view.trips).sort((a, b) => (a.createdHlc < b.createdHlc ? 1 : -1))
  const pendingTrips = new Set(s.pending.map((o) => o.path.split('/')[1]))

  const create = () => {
    const id = `TRP-${2000 + Math.floor(Math.random() * 8000)}`
    const r = client.emit('trip.create', `trips/${id}`, { name: name.trim() || 'Fuel delivery', depot: DEFAULT_DEPOT })
    if (r.status !== 'rejected') {
      setName('')
      onOpen(id)
    }
  }

  return (
    <div className="space-y-4">
      {trips.length === 0 && (
        <Welcome
          onShare={onShare}
          onSample={() => {
            const id = loadSample(client)
            if (id) onOpen(id)
          }}
        />
      )}
      <Card title={trips.length ? 'New trip plan' : 'Or start from scratch'}>
        <form
          className="flex flex-col gap-2 sm:flex-row"
          onSubmit={(e) => {
            e.preventDefault()
            create()
          }}
        >
          <input className={inputClass} placeholder="e.g. Sohar → Nizwa diesel run" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} />
          <Button variant="primary" type="submit" className="shrink-0">
            Start planning
          </Button>
        </form>
        <p className="mt-2 text-xs text-slate-500">Works without internet. Every change is saved on this device first, then shared with your other screens.</p>
      </Card>

      {trips.length > 0 && (
        <div className="grid gap-3 sm:grid-cols-2">
          {trips.map((t) => (
            <button
              key={t.id}
              onClick={() => onOpen(t.id)}
              className="rounded-2xl border border-slate-200/80 bg-white p-4 text-left shadow-card transition hover:-translate-y-0.5 hover:border-brand-300 hover:shadow-lift dark:border-slate-800 dark:bg-slate-900 dark:hover:border-brand-600"
            >
              <div className="flex items-center gap-2">
                <span className="font-mono text-sm font-semibold text-slate-900 dark:text-white">{t.id}</span>
                {pendingTrips.has(t.id) && <PendingDot />}
                <span className="ml-auto">
                  {t.status === 'dispatched' ? (
                    <Badge tone="green">Dispatched</Badge>
                  ) : t.conflicts.length ? (
                    <Badge tone="rose">⚠️ Needs a decision</Badge>
                  ) : (
                    <Badge tone="sky">{STEP_LABELS[t.step]}</Badge>
                  )}
                </span>
              </div>
              <div className="mt-1 truncate text-sm text-slate-600 dark:text-slate-300">{t.name}</div>
              <div className="mt-3 flex items-center justify-between gap-2">
                <StepDots trip={t} />
                <span className="text-xs text-slate-400">
                  {str(t, 'tanker') || 'no tanker'} · {activeStops(t).length} deliver{activeStops(t).length === 1 ? 'y' : 'ies'} · {hlcClock(t.createdHlc)}
                </span>
              </div>
            </button>
          ))}
          <button
            onClick={() => {
              const id = loadSample(client)
              if (id) onOpen(id)
            }}
            className="rounded-2xl border border-dashed border-slate-300 p-4 text-sm text-slate-500 transition hover:border-brand-400 hover:text-brand-700 dark:border-slate-700"
          >
            + Load another sample trip
          </button>
        </div>
      )}
    </div>
  )
}
