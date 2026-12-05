import { useCallback, useEffect, useRef, useState } from 'react'
import { ConflictAlert } from './components/ConflictAlert'
import { DevPanel } from './components/DevPanel'
import { ShareDialog } from './components/ShareDialog'
import { HandoffCard } from './components/HandoffCard'
import { Header, type View } from './components/Header'
import { DevicesPanel, LedgerPanel, SetAsidePanel } from './components/Sidebar'
import { Timeline } from './components/Timeline'
import { Toast } from './components/Toast'
import { TripList } from './components/TripList'
import { TripView } from './components/TripView'
import { Button } from './components/ui'
import { useClient, useSync } from './lib/useSync'
import type { DeviceUI } from './lib/types'

interface Route {
  view: View
  tripId?: string
}

function readRoute(): Route {
  const p = new URLSearchParams(location.search)
  const trip = p.get('trip')
  if (trip) return { view: 'trip', tripId: trip }
  if (p.get('view') === 'timeline') return { view: 'timeline' }
  return { view: 'trips' }
}

function writeRoute(r: Route) {
  const p = new URLSearchParams(location.search)
  p.delete('trip')
  p.delete('view')
  if (r.view === 'trip' && r.tripId) p.set('trip', r.tripId)
  if (r.view === 'timeline') p.set('view', 'timeline')
  const q = p.toString()
  history.pushState(null, '', q ? `?${q}` : location.pathname)
}

export default function App() {
  const s = useSync()
  const client = useClient()
  const [route, setRoute] = useState<Route>(readRoute)
  const [draftStop, setDraftStop] = useState('')
  const [draftFuel, setDraftFuel] = useState('')
  const [devOpen, setDevOpen] = useState(false)
  const [shareOpen, setShareOpen] = useState(false)
  const restored = useRef(false)

  const navigate = useCallback((r: Route) => {
    writeRoute(r)
    setRoute(r)
    window.scrollTo(0, 0)
  }, [])

  useEffect(() => {
    const onPop = () => setRoute(readRoute())
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])

  const applyUI = useCallback(
    (ui: DeviceUI, includeRoute: boolean) => {
      if (includeRoute && ui.view === 'trip' && ui.tripId) navigate({ view: 'trip', tripId: ui.tripId })
      if (includeRoute && ui.view === 'timeline') navigate({ view: 'timeline' })
      setDraftStop(ui.draftStop ?? '')
      setDraftFuel(ui.draftFuel ?? '')
      if (ui.scrollY) setTimeout(() => window.scrollTo({ top: ui.scrollY, behavior: 'smooth' }), 80)
    },
    [navigate],
  )

  // Same-device recovery: after a crash or a closed tab, put the user back
  // where this device last was (screen, half-typed fields, scroll).
  useEffect(() => {
    if (!s.ready || restored.current) return
    restored.current = true
    const mine = s.view.devices[client.identity.deviceId]?.ui
    if (!mine) return
    const urlHasRoute = readRoute().view !== 'trips'
    if (!urlHasRoute || readRoute().tripId === mine.tripId) applyUI(mine, !urlHasRoute)
  }, [s.ready, s.view.devices, client, applyUI])

  // Capture: where the user is, as ephemeral state (latest wins, never a conflict).
  const trip = route.tripId ? s.view.trips[route.tripId] : undefined
  const latest = useRef<Omit<DeviceUI, 'label' | 'at' | 'pending'>>({ view: 'trips' })
  latest.current = { view: route.view, tripId: route.tripId, step: trip?.step, scrollY: Math.round(window.scrollY), draftStop, draftFuel }
  const timer = useRef<number>()
  const capture = useCallback(() => {
    if (!restored.current) return
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => client.emitUI({ ...latest.current, scrollY: Math.round(window.scrollY) }), 400)
  }, [client])
  useEffect(capture, [capture, route.view, route.tripId, trip?.step, draftStop, draftFuel])
  useEffect(() => {
    window.addEventListener('scroll', capture, { passive: true })
    return () => window.removeEventListener('scroll', capture)
  }, [capture])

  if (s.error) {
    return (
      <div className="flex min-h-screen items-center justify-center p-6 text-center">
        <div>
          <p className="font-semibold">Could not start the app</p>
          <p className="mt-1 text-sm text-slate-500">{s.error}</p>
        </div>
      </div>
    )
  }
  if (!s.ready) {
    return <div className="flex min-h-screen items-center justify-center text-sm text-slate-500">Restoring your session…</div>
  }

  return (
    <>
      <Header view={route.view} onNav={(v) => navigate({ view: v })} devOpen={devOpen} onToggleDev={() => setDevOpen(!devOpen)} onShare={() => setShareOpen(true)} />
      <main className={`mx-auto grid max-w-6xl gap-5 px-4 py-5 lg:grid-cols-[minmax(0,1fr)_20rem] ${devOpen ? 'pb-64 md:pb-48' : ''}`}>
        <div className="min-w-0 space-y-4">
          <ConflictAlert currentTripId={route.view === 'trip' ? route.tripId : undefined} onOpen={(id) => navigate({ view: 'trip', tripId: id })} />
          <HandoffCard
            currentTripId={route.tripId}
            onResume={(ui) => applyUI(ui, true)}
          />
          {route.view === 'trips' && <TripList onOpen={(id) => navigate({ view: 'trip', tripId: id })} onShare={() => setShareOpen(true)} />}
          {route.view === 'trip' &&
            (trip ? (
              <TripView
                key={trip.id}
                trip={trip}
                drafts={{ stop: draftStop, fuel: draftFuel, setStop: setDraftStop, setFuel: setDraftFuel }}
                onBack={() => navigate({ view: 'trips' })}
              />
            ) : (
              <div className="rounded-xl border border-dashed border-slate-300 p-8 text-center text-sm text-slate-500 dark:border-slate-700">
                {s.connection === 'online' ? (
                  <>
                    Trip {route.tripId} isn’t in this session. It may belong to another session, or the server was restarted and its data cleared.
                  </>
                ) : (
                  <>Trip {route.tripId} isn’t on this device yet. It will appear once this device is back online.</>
                )}
                <div className="mt-3">
                  <Button variant="primary" onClick={() => navigate({ view: 'trips' })}>Back to all trips</Button>
                </div>
              </div>
            ))}
          {route.view === 'timeline' && <Timeline />}
        </div>
        <aside className="space-y-4">
          <SetAsidePanel />
          <LedgerPanel />
          <DevicesPanel />
        </aside>
      </main>
      {devOpen && <DevPanel />}
      {shareOpen && <ShareDialog onClose={() => setShareOpen(false)} />}
      <Toast raised={devOpen} />
    </>
  )
}
