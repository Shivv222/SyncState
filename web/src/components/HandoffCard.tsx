import { useEffect, useState } from 'react'
import { ago } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { STEPS, type DeviceUI } from '../lib/types'
import { Button } from './ui'

/**
 * "Continue from Laptop A — TRP-2041 · step 3/5 · 2 unsaved changes."
 * Offered when another device of this user was more recently somewhere
 * this device is not.
 */
export function HandoffCard({ currentTripId, onResume }: { currentTripId?: string; onResume: (ui: DeviceUI) => void }) {
  const client = useClient()
  const s = useSync()
  const [dismissed, setDismissed] = useState<string | null>(() => sessionStorage.getItem('statesync.handoff.dismissed'))
  const [, tick] = useState(0)
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), 1000)
    return () => clearInterval(t)
  }, [])

  const me = client.identity.deviceId
  const mine = s.view.devices[me]
  const candidates = Object.values(s.view.devices)
    .filter((d) => d.deviceId !== me && d.ui?.view === 'trip' && d.ui.tripId && s.view.trips[d.ui.tripId])
    .filter((d) => !mine || d.hlc > mine.hlc)
    .filter((d) => Date.now() - (d.ui.at ?? 0) < 6 * 60 * 60 * 1000)
    .sort((a, b) => (a.hlc < b.hlc ? 1 : -1))
  const other = candidates[0]
  if (!other || other.hlc === dismissed) return null
  const ui = other.ui
  if (ui.tripId === currentTripId && !ui.draftStop && !ui.draftFuel) return null

  const presence = s.devices.find((d) => d.id === other.deviceId)
  const trip = s.view.trips[ui.tripId!]
  const step = ui.step ?? trip.step
  const unsaved = (ui.pending ?? 0) + (ui.draftStop ? 1 : 0) + (ui.draftFuel ? 1 : 0)
  const status = presence?.online
    ? `active ${ago(Date.now() - ui.at)} ago`
    : `offline ${ago(Date.now() - Date.parse(presence?.lastSeenAt ?? new Date(ui.at).toISOString()))}`

  const dismiss = () => {
    sessionStorage.setItem('statesync.handoff.dismissed', other.hlc)
    setDismissed(other.hlc)
  }

  return (
    <div className="flex flex-col gap-3 rounded-2xl border border-brand-200 bg-brand-50/60 p-4 shadow-card sm:flex-row sm:items-center dark:border-brand-800 dark:bg-brand-950/40">
      <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-brand-600 text-lg text-white" aria-hidden>
        ⇄
      </div>
      <div className="min-w-0 flex-1">
        <div className="text-sm font-semibold text-slate-900 dark:text-white">Continue from {ui.label || other.deviceId}</div>
        <div className="text-sm text-slate-600 dark:text-slate-300">
          <span className="font-mono">{ui.tripId}</span> · step {STEPS.indexOf(step) + 1}/{STEPS.length} · {unsaved} unsaved change{unsaved === 1 ? '' : 's'} · {status}
        </div>
        {(ui.draftStop || ui.draftFuel) && (
          <div className="mt-0.5 text-xs text-amber-700 dark:text-amber-400">
            Was typing: {[ui.draftStop && `stop “${ui.draftStop}”`, ui.draftFuel && `fuel “${ui.draftFuel}”`].filter(Boolean).join(', ')}
          </div>
        )}
      </div>
      <div className="flex gap-2">
        <Button variant="ghost" onClick={dismiss}>
          Not now
        </Button>
        <Button
          variant="primary"
          onClick={() => {
            dismiss()
            onResume(ui)
          }}
        >
          Resume here
        </Button>
      </div>
    </div>
  )
}
