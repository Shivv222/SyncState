import { placeXY } from '../lib/catalog'

export interface MapStop {
  id: string
  name: string
  pending: boolean
}

/** A schematic route sketch: synced stops solid, unsynced ones amber, the draft dashed. */
export function RouteMap({ depot, stops, draft }: { depot?: { name: string; town: string }; stops: MapStop[]; draft?: string }) {
  const start = depot ? { ...placeXY(depot.name, 0) } : null
  const pts = stops.map((s, i) => ({ ...s, ...placeXY(s.name, i + 1) }))
  const draftPt = draft?.trim() ? { name: draft.trim(), ...placeXY(draft.trim(), pts.length) } : null
  const line = [...(start ? [start] : []), ...pts].map((p) => `${p.x},${p.y}`).join(' ')
  const last = pts[pts.length - 1] ?? start

  return (
    <svg viewBox="0 0 100 100" className="aspect-[4/3] w-full rounded-lg bg-sky-50 dark:bg-slate-950" role="img" aria-label="Route sketch">
      <defs>
        <pattern id="grid" width="10" height="10" patternUnits="userSpaceOnUse">
          <circle cx="1" cy="1" r="0.35" className="fill-slate-300 dark:fill-slate-700" />
        </pattern>
      </defs>
      <rect width="100" height="100" fill="url(#grid)" />
      <path d="M100 0 L68 0 Q72 18 86 30 Q100 40 100 48 Z" className="fill-sky-200/70 dark:fill-sky-950" />
      <text x="96" y="8" textAnchor="end" className="fill-sky-600/70 dark:fill-sky-500/60" fontSize="3.2">
        Gulf of Oman
      </text>
      {pts.length + (start ? 1 : 0) > 1 && <polyline points={line} fill="none" strokeWidth="1.2" strokeLinejoin="round" className="stroke-slate-700 dark:stroke-slate-300" />}
      {draftPt && last && (
        <line x1={last.x} y1={last.y} x2={draftPt.x} y2={draftPt.y} strokeWidth="1" strokeDasharray="2 1.5" className="stroke-amber-500" />
      )}
      {pts.map((p, i) => (
        <g key={p.id}>
          <circle cx={p.x} cy={p.y} r="2.6" className={p.pending ? 'fill-amber-400 stroke-amber-700' : 'fill-white stroke-slate-800 dark:fill-slate-900 dark:stroke-slate-200'} strokeWidth="0.7" />
          <text x={p.x} y={p.y + 1} textAnchor="middle" fontSize="2.6" fontWeight="700" className={p.pending ? 'fill-amber-900' : 'fill-slate-800 dark:fill-slate-100'}>
            {i + 1}
          </text>
          <text x={p.x + 3.6} y={p.y + 1} fontSize="3.4" className={p.pending ? 'fill-amber-700 dark:fill-amber-400' : 'fill-slate-700 dark:fill-slate-200'}>
            {p.name}
            {p.pending ? ' (unsaved)' : ''}
          </text>
        </g>
      ))}
      {start && depot && (
        <g>
          <rect x={start.x - 3} y={start.y - 3} width="6" height="6" rx="1" className="fill-slate-800 dark:fill-slate-200" />
          <text x={start.x} y={start.y + 1.2} textAnchor="middle" fontSize="3" fontWeight="700" className="fill-white dark:fill-slate-900">
            D
          </text>
          <text x={start.x + 4} y={start.y - 2.4} fontSize="3.2" fontWeight="600" className="fill-slate-800 dark:fill-slate-100">
            {depot.name}
          </text>
        </g>
      )}
      {draftPt && (
        <g>
          <circle cx={draftPt.x} cy={draftPt.y} r="2.4" fill="none" strokeWidth="0.7" strokeDasharray="1.2 0.8" className="stroke-amber-500" />
          <text x={draftPt.x + 3.4} y={draftPt.y + 1} fontSize="3.2" fontStyle="italic" className="fill-amber-600 dark:fill-amber-400">
            {draftPt.name} (typing…)
          </text>
        </g>
      )}
      {pts.length === 0 && !draftPt && (
        <text x="50" y="52" textAnchor="middle" fontSize="3.6" className="fill-slate-400">
          Add where the fuel goes
        </text>
      )}
    </svg>
  )
}
