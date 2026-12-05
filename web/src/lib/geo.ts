// Real coordinates for any place name: the built-in list first, then
// OpenStreetMap's Nominatim search (limited to Oman). Lookups are cached on
// the device and sent one at a time, as Nominatim's usage policy asks.

import { useEffect, useState } from 'react'
import { GEO } from './catalog'

export type LatLng = [number, number]

const memo = new Map<string, LatLng | null>()
let queue: Promise<unknown> = Promise.resolve()
const storeKey = (name: string) => `statesync.geo.${name.toLowerCase()}`

function cached(name: string): LatLng | null | undefined {
  if (GEO[name]) return GEO[name]
  if (memo.has(name)) return memo.get(name)
  try {
    const raw = localStorage.getItem(storeKey(name))
    if (raw) {
      const v = JSON.parse(raw) as LatLng | null
      memo.set(name, v)
      return v
    }
  } catch {
    /* ignore */
  }
  return undefined
}

async function lookup(name: string): Promise<LatLng | null> {
  const url = `https://nominatim.openstreetmap.org/search?format=jsonv2&limit=1&countrycodes=om&q=${encodeURIComponent(name)}`
  try {
    const res = await fetch(url, { headers: { Accept: 'application/json' } })
    if (!res.ok) return null
    const [hit] = (await res.json()) as { lat: string; lon: string }[]
    const v: LatLng | null = hit ? [Number(hit.lat), Number(hit.lon)] : null
    memo.set(name, v)
    try {
      localStorage.setItem(storeKey(name), JSON.stringify(v))
    } catch {
      /* ignore */
    }
    return v
  } catch {
    return null // offline: try again next time, don't remember the miss
  }
}

/** Coordinates for a place, looking it up if needed (one request at a time, ≤ 1/s). */
export function geocode(name: string): Promise<LatLng | null> {
  const hit = cached(name)
  if (hit !== undefined) return Promise.resolve(hit)
  const p = queue.then(async () => {
    const again = cached(name)
    if (again !== undefined) return again
    const v = await lookup(name)
    await new Promise((r) => setTimeout(r, 1100))
    return v
  })
  queue = p.catch(() => undefined)
  return p
}

/** name → coordinates, null (not found), or undefined (still looking). */
export function useGeocode(names: string[]): Record<string, LatLng | null | undefined> {
  const key = names.join('|')
  const [found, setFound] = useState<Record<string, LatLng | null | undefined>>(() => Object.fromEntries(names.map((n) => [n, cached(n)])))
  useEffect(() => {
    let live = true
    setFound(Object.fromEntries(names.map((n) => [n, cached(n)])))
    for (const n of names) {
      if (cached(n) !== undefined) continue
      void geocode(n).then((v) => live && setFound((f) => ({ ...f, [n]: v })))
    }
    return () => {
      live = false
    }
  }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  return found
}
