// Reference data for the fuel-dispatch domain (northern Oman depot network).

export const TANKERS = [
  { id: 'OM-4471', capacity: 32000, kind: 'Diesel · 3 compartments' },
  { id: 'OM-5502', capacity: 36000, kind: 'Diesel · 4 compartments' },
  { id: 'OM-1180', capacity: 24000, kind: 'Petrol · 2 compartments' },
  { id: 'OM-7719', capacity: 30000, kind: 'Jet A-1 · 3 compartments' },
]

/** Where tankers load. Every trip starts at one of these. */
export const DEPOTS = [
  { name: 'Sohar Terminal', town: 'Sohar' },
  { name: 'Mina Al Fahal', town: 'Muscat' },
]
export const DEFAULT_DEPOT = DEPOTS[0].name
export const depotTown = (name: string) => DEPOTS.find((d) => d.name === name)?.town ?? name

export const DRIVERS = [
  { name: 'R. Al-Harthy', licence: 'ADR · hazmat', base: 'Sohar' },
  { name: 'S. Al-Busaidi', licence: 'ADR · hazmat', base: 'Muscat' },
  { name: 'K. Al-Amri', licence: 'ADR', base: 'Nizwa' },
  { name: 'M. Al-Balushi', licence: 'ADR · hazmat', base: 'Ibri' },
]

/** Approximate positions on a 0–100 grid for the route sketch. */
export const PLACES: Record<string, { x: number; y: number }> = {
  Sohar: { x: 30, y: 14 },
  Barka: { x: 58, y: 30 },
  Muscat: { x: 76, y: 34 },
  Rustaq: { x: 44, y: 38 },
  Nizwa: { x: 56, y: 60 },
  Ibri: { x: 18, y: 62 },
  Sur: { x: 92, y: 56 },
  Adam: { x: 62, y: 82 },
  Bahla: { x: 46, y: 62 },
  Duqm: { x: 84, y: 94 },
  // depots (at the ports)
  'Sohar Terminal': { x: 36, y: 8 },
  'Mina Al Fahal': { x: 82, y: 28 },
}

export const PLACE_NAMES = Object.keys(PLACES).filter((n) => !DEPOTS.some((d) => d.name === n))

export function placeXY(name: string, i: number): { x: number; y: number } {
  const p = PLACES[name]
  if (p) return p
  // Unknown places get a stable position derived from the name.
  let h = 0
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) % 997
  return { x: 10 + (h % 80), y: 10 + ((h * 7 + i * 13) % 80) }
}

export const tankerCapacity = (id: string) => TANKERS.find((t) => t.id === id)?.capacity ?? 60000

/**
 * Real positions [lat, lng] for the live road map, from OpenStreetMap
 * (Nominatim). Towns are the town centre; depots are the terminals.
 */
export const GEO: Record<string, [number, number]> = {
  'Sohar Terminal': [24.4908, 56.6142], // Sohar Port
  'Mina Al Fahal': [23.6231, 58.5182], // Mina Al Fahal oil terminal, Muscat
  Sohar: [24.342, 56.7298],
  Barka: [23.6666, 57.8821],
  Muscat: [23.6124, 58.5938],
  Rustaq: [23.3935, 57.4254],
  Nizwa: [22.9324, 57.5311],
  Ibri: [23.2162, 56.5154],
  Sur: [22.5693, 59.5296],
  Adam: [22.384, 57.524],
  Bahla: [22.9985, 57.3168],
  Duqm: [19.623, 57.634],
}
