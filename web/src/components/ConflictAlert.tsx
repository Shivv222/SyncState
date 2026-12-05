import { useEffect, useRef } from 'react'
import { FIELD_LABELS } from '../lib/format'
import { useClient, useSync } from '../lib/useSync'
import { Button } from './ui'

/**
 * Open conflicts need a person to decide. Wherever the user is, say so once
 * (popup, only when it is not the trip on screen) and keep a banner with a
 * way to the decision until it is made.
 * On the trip itself the full conflict card is shown instead.
 */
export function ConflictAlert({ currentTripId, onOpen }: { currentTripId?: string; onOpen: (tripId: string) => void }) {
  const client = useClient()
  const s = useSync()
  const open = Object.values(s.view.trips).flatMap((t) => t.conflicts.map((c) => ({ trip: t, c })))

  // Announce each conflict once, the moment it appears on this screen.
  const seen = useRef<Set<string> | null>(null)
  useEffect(() => {
    const ids = new Set(open.map((x) => `${x.trip.id}/${x.c.field}`))
    if (seen.current) {
      // On the trip itself the red card is already in view; a popup would only repeat it.
      const fresh = open.find((x) => !seen.current!.has(`${x.trip.id}/${x.c.field}`) && x.trip.id !== currentTripId)
      if (fresh) client.toast(`Two screens changed the ${FIELD_LABELS[fresh.c.field] ?? fresh.c.field} on ${fresh.trip.id}. Pick which value to keep.`, 'warn')
    }
    seen.current = ids
  })

  const elsewhere = open.filter((x) => x.trip.id !== currentTripId)
  if (!elsewhere.length) return null
  return (
    <div className="space-y-2">
      {elsewhere.map(({ trip, c }) => (
        <div key={`${trip.id}/${c.field}`} className="flex flex-col gap-2 rounded-xl border border-rose-300 bg-rose-50 p-3 sm:flex-row sm:items-center dark:border-rose-900 dark:bg-rose-950/50">
          <span className="text-lg" aria-hidden>
            ⚠️
          </span>
          <div className="flex-1 text-sm text-rose-900 dark:text-rose-200">
            <span className="font-semibold">Needs your decision:</span> the {FIELD_LABELS[c.field] ?? c.field} on <span className="font-mono">{trip.id}</span> was set to {c.candidates.length} different values on different screens.
          </div>
          <Button variant="danger" onClick={() => onOpen(trip.id)}>
            Choose a value
          </Button>
        </div>
      ))}
    </div>
  )
}
