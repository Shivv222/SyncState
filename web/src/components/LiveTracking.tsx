import L from 'leaflet'
import 'leaflet/dist/leaflet.css'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useGeocode } from '../lib/geo'
import { useSync } from '../lib/useSync'
import { activeStops, str, type Trip } from '../lib/types'
import { Badge, Button, Card, cx } from './ui'

/*
 * After dispatch: the tanker driving the real road route on a live map.
 *
 * The road geometry comes from OSRM (OpenStreetMap routing). The drive itself
 * is simulated for the demo, compressed to a short time. It is timed from the
 * moment of dispatch (a synced ledger entry), so every screen shows the
 * tanker in the same place.
 */

type LatLng = [number, number]

interface Route {
  coords: LatLng[] // the road, as [lat, lng]
  cum: number[] // metres travelled at each coordinate
  stopAt: number[] // metres travelled when each waypoint (depot, stop 1, …) is reached
  distance: number // metres
  duration: number // seconds, real-world estimate
  road: boolean // false = straight-line fallback
}

const toRad = (d: number) => (d * Math.PI) / 180
function metres(a: LatLng, b: LatLng) {
  const R = 6371000
  const dLat = toRad(b[0] - a[0])
  const dLng = toRad(b[1] - a[1])
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(toRad(a[0])) * Math.cos(toRad(b[0])) * Math.sin(dLng / 2) ** 2
  return 2 * R * Math.asin(Math.sqrt(h))
}

function build(coords: LatLng[], waypoints: LatLng[], duration: number | null, road: boolean): Route {
  const cum = [0]
  for (let i = 1; i < coords.length; i++) cum.push(cum[i - 1] + metres(coords[i - 1], coords[i]))
  // Where along the road each waypoint is: the nearest road point, searching forward.
  const stopAt: number[] = []
  let from = 0
  for (const w of waypoints) {
    let best = from
    for (let i = from; i < coords.length; i++) if (metres(coords[i], w) < metres(coords[best], w)) best = i
    stopAt.push(cum[best])
    from = best
  }
  const distance = cum[cum.length - 1]
  return { coords, cum, stopAt, distance, duration: duration ?? distance / 16.7 /* ~60 km/h */, road }
}

const cache = new Map<string, Route>()

async function fetchRoute(points: LatLng[]): Promise<Route> {
  const key = points.map((p) => p.join(',')).join(';')
  const hit = cache.get(key)
  if (hit) return hit
  try {
    const stored = localStorage.getItem(`statesync.route.${key}`)
    if (stored) {
      const r = JSON.parse(stored) as Route
      cache.set(key, r)
      return r
    }
  } catch {
    /* ignore */
  }
  const lngLat = points.map(([lat, lng]) => `${lng},${lat}`).join(';')
  const ctl = new AbortController()
  const timer = setTimeout(() => ctl.abort(), 8000)
  try {
    const res = await fetch(`https://router.project-osrm.org/route/v1/driving/${lngLat}?overview=full&geometries=geojson`, { signal: ctl.signal })
    const data = (await res.json()) as { code: string; routes?: { geometry: { coordinates: [number, number][] }; duration: number }[] }
    if (data.code !== 'Ok' || !data.routes?.length) throw new Error(data.code)
    const coords = data.routes[0].geometry.coordinates.map(([lng, lat]) => [lat, lng] as LatLng)
    const r = build(coords, points, data.routes[0].duration, true)
    cache.set(key, r)
    try {
      localStorage.setItem(`statesync.route.${key}`, JSON.stringify(r))
    } catch {
      /* ignore */
    }
    return r
  } catch {
    // Offline or routing unavailable: straight lines between the places.
    return build(points, points, null, false)
  } finally {
    clearTimeout(timer)
  }
}

function positionAt(r: Route, travelled: number): LatLng {
  if (travelled <= 0) return r.coords[0]
  if (travelled >= r.distance) return r.coords[r.coords.length - 1]
  let lo = 0
  let hi = r.cum.length - 1
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1
    if (r.cum[mid] <= travelled) lo = mid
    else hi = mid
  }
  const t = (travelled - r.cum[lo]) / (r.cum[hi] - r.cum[lo] || 1)
  const [a, b] = [r.coords[lo], r.coords[hi]]
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t]
}

const km = (m: number) => `${(m / 1000).toFixed(m < 10000 ? 1 : 0)} km`
const hm = (s: number) => {
  const h = Math.floor(s / 3600)
  const m = Math.round((s % 3600) / 60)
  return h ? `${h} h ${m} min` : `${m} min`
}

const SPEEDS = [
  { secs: 30, label: 'Fast · 30 s' },
  { secs: 8, label: 'Very fast · 15 s' },
  { secs: 60, label: 'Normal · 1 min' },
  { secs: 180, label: 'Slow · 3 min' },
]

const pin = (html: string, cls: string) => L.divIcon({ html: `<div class="${cls}">${html}</div>`, className: '', iconSize: [26, 26], iconAnchor: [13, 13] })

export function LiveTracking({ trip }: { trip: Trip }) {
  const s = useSync()
  const depot = str(trip, 'depot')
  const stops = activeStops(trip)
  const names = useMemo(() => [depot, ...stops.map((x) => x.name)].filter(Boolean), [depot, stops])
  // Real coordinates: built-in places, or looked up on OpenStreetMap.
  const geo = useGeocode(names)
  const looking = names.some((n) => geo[n] === undefined)
  const known = names.filter((n) => geo[n])
  const unknown = names.filter((n) => geo[n] === null)
  const points = useMemo(() => (looking ? [] : known.map((n) => geo[n]!)), [looking, known.join('|')]) // eslint-disable-line react-hooks/exhaustive-deps

  const [route, setRoute] = useState<Route | null>(null)
  useEffect(() => {
    if (points.length < 2) return
    let live = true
    void fetchRoute(points).then((r) => live && setRoute(r))
    return () => {
      live = false
    }
  }, [points])

  // Timed from the dispatch itself, so all screens agree on where the tanker is.
  const entry = trip.dispatchKey ? s.view.ledger[trip.dispatchKey] : undefined
  const dispatchedAt = entry ? Number(entry.hlc.slice(0, 13)) : null
  const [replayFrom, setReplayFrom] = useState<number | null>(null)
  const startedAt = replayFrom ?? dispatchedAt ?? Date.now()
  const [speed, setSpeed] = useState(SPEEDS[0].secs)
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    let raf = 0
    const loop = () => {
      setNow(Date.now())
      raf = requestAnimationFrame(loop)
    }
    raf = requestAnimationFrame(loop)
    return () => cancelAnimationFrame(raf)
  }, [])

  const f = route ? Math.min(1, Math.max(0, (now - startedAt) / (speed * 1000))) : 0
  const travelled = route ? f * route.distance : 0
  const reached = route ? route.stopAt.filter((m, i) => i > 0 && travelled >= m - 1).length : 0
  const done = f >= 1
  const nextName = known[reached + 1]

  // ---- the map ----
  const el = useRef<HTMLDivElement>(null)
  const map = useRef<L.Map | null>(null)
  const layers = useRef<{ done?: L.Polyline; truck?: L.Marker; stops: L.Marker[] }>({ stops: [] })

  useEffect(() => {
    if (!el.current || !route) return
    const m = L.map(el.current, { scrollWheelZoom: false, attributionControl: true })
    map.current = m
    // Standard OpenStreetMap tiles (free, no key). Place names are shown in
    // the local language, here Arabic.
    L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 18,
      attribution: '© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors · routing © OSRM',
    }).addTo(m)
    const line = L.polyline(route.coords, { color: '#94a3b8', weight: 5, opacity: 0.9, dashArray: route.road ? undefined : '6 8' }).addTo(m)
    layers.current.done = L.polyline([], { color: '#0ea5e9', weight: 6 }).addTo(m)
    route.stopAt.forEach((_, i) => {
      const at = known[i] ? geo[known[i]]! : route.coords[0]
      const mk =
        i === 0
          ? L.marker(at, { icon: pin('D', 'ss-pin ss-depot') }).bindTooltip(`${known[0]} (depot)`)
          : L.marker(at, { icon: pin(String(i), 'ss-pin') }).bindTooltip(known[i])
      mk.addTo(m)
      layers.current.stops.push(mk)
    })
    layers.current.truck = L.marker(route.coords[0], { icon: L.divIcon({ html: '<div class="ss-truck">🚚</div>', className: '', iconSize: [34, 34], iconAnchor: [17, 17] }), zIndexOffset: 1000 }).addTo(m)
    m.fitBounds(line.getBounds(), { padding: [30, 30] })
    return () => {
      m.remove()
      map.current = null
      layers.current = { stops: [] }
    }
  }, [route]) // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!route) return
    const pos = positionAt(route, travelled)
    layers.current.truck?.setLatLng(pos)
    const doneCoords = route.coords.filter((_, i) => route.cum[i] <= travelled)
    layers.current.done?.setLatLngs([...doneCoords, pos])
    layers.current.stops.forEach((mk, i) => {
      if (i === 0) return
      const isDone = i <= reached
      mk.setIcon(pin(isDone ? '✓' : String(i), isDone ? 'ss-pin ss-done' : 'ss-pin'))
    })
  }, [route, travelled, reached])

  if (looking) {
    return (
      <Card title="Live delivery tracking">
        <p className="text-sm text-slate-500">Finding the places on the map…</p>
      </Card>
    )
  }
  if (known.length < 2) {
    return (
      <Card title="Live delivery tracking">
        <p className="text-sm text-slate-500">The map needs a depot and at least one known place. {unknown.length > 0 && `Not on the map: ${unknown.join(', ')}.`}</p>
      </Card>
    )
  }

  return (
    <Card
      title={
        <span className="flex items-center gap-2">
          Live delivery tracking <Badge tone="violet">simulated drive</Badge>
        </span>
      }
      actions={
        <select className="rounded-md border border-slate-300 bg-transparent px-1.5 py-0.5 text-xs dark:border-slate-700" value={speed} onChange={(e) => setSpeed(Number(e.target.value))} aria-label="Demo speed">
          {SPEEDS.map((x) => (
            <option key={x.secs} value={x.secs}>
              {x.label}
            </option>
          ))}
        </select>
      }
    >
      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span className={cx('font-semibold', done ? 'text-emerald-700 dark:text-emerald-400' : 'text-slate-900 dark:text-white')}>
            {!route ? 'Finding the road route…' : done ? '✓ All deliveries made' : f === 0 ? `Loading at ${known[0]}` : `On the way to ${nextName}`}
          </span>
          {route && !done && <span className="text-slate-500">{km(route.distance - travelled)} to go</span>}
        </div>
        <div className="h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
          <div className="h-full rounded-full bg-brand-500" style={{ width: `${f * 100}%` }} />
        </div>
        <div className="isolate overflow-hidden rounded-lg border border-slate-200 dark:border-slate-700">
          <div ref={el} className="h-80 w-full bg-slate-100 dark:bg-slate-800" />
        </div>
        {route && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500">
            <span>
              {route.road ? 'Real road route' : 'Straight lines (road route unavailable offline)'} · {km(route.distance)} · about {hm(route.duration)} of real driving, sped up for the demo
            </span>
            {done && (
              <Button className="px-2 py-1 text-xs" onClick={() => setReplayFrom(Date.now())}>
                ↻ Replay the drive
              </Button>
            )}
          </div>
        )}
        <ol className="space-y-1 text-sm">
          {known.map((n, i) => (
            <li key={n + i} className="flex items-center gap-2">
              <span className={cx('flex h-5 w-5 items-center justify-center rounded text-[11px] font-bold', i === 0 ? 'bg-slate-800 text-white dark:bg-slate-200 dark:text-slate-900' : i <= reached ? 'bg-emerald-500 text-white' : 'bg-slate-200 text-slate-600 dark:bg-slate-700 dark:text-slate-200')}>
                {i === 0 ? 'D' : i <= reached ? '✓' : i}
              </span>
              <span className={i > 0 && i <= reached ? 'text-slate-400 line-through' : ''}>{n}</span>
              <span className="text-xs text-slate-400">{i === 0 ? 'depot · loaded' : i <= reached ? 'delivered' : i === reached + 1 && route && f > 0 ? 'next' : ''}</span>
            </li>
          ))}
        </ol>
        {unknown.length > 0 && <p className="text-xs text-amber-600">Couldn’t find on the map of Oman, so skipped: {unknown.join(', ')}.</p>}
        <p className="text-xs text-slate-400">The drive is timed from the moment of dispatch, so every screen shows the tanker in the same place.</p>
      </div>
    </Card>
  )
}
