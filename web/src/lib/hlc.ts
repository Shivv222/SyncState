// Hybrid logical clock, same wire format as server/internal/hlc:
// "WWWWWWWWWWWWW:LLLL:node". Fixed widths make string order = causal order.

const fmt = (wall: number, logical: number, node: string) =>
  `${String(wall).padStart(13, '0')}:${String(logical).padStart(4, '0')}:${node}`

function parse(ts: string): { wall: number; logical: number } | null {
  const [w, l] = ts.split(':')
  const wall = Number(w)
  const logical = Number(l)
  return Number.isFinite(wall) && Number.isFinite(logical) ? { wall, logical } : null
}

export class HLC {
  private wall = 0
  private logical = 0
  private readonly storageKey: string

  constructor(private readonly node: string) {
    this.storageKey = `statesync.hlc.${node}`
    // Persisted so timestamps keep increasing across reloads even if the
    // device clock jumps backwards.
    try {
      const saved = parse(localStorage.getItem(this.storageKey) ?? '')
      if (saved) ({ wall: this.wall, logical: this.logical } = saved)
    } catch {
      /* storage unavailable: start fresh */
    }
  }

  now(): string {
    const pt = Date.now()
    if (pt > this.wall) {
      this.wall = pt
      this.logical = 0
    } else {
      this.logical++
    }
    return this.save()
  }

  update(remote: string): void {
    const r = parse(remote)
    if (!r) return
    const pt = Date.now()
    const wall = Math.max(pt, this.wall, r.wall)
    if (wall === this.wall && wall === r.wall) this.logical = Math.max(this.logical, r.logical) + 1
    else if (wall === this.wall) this.logical++
    else if (wall === r.wall) this.logical = r.logical + 1
    else this.logical = 0
    this.wall = wall
    this.save()
  }

  private save(): string {
    const ts = fmt(this.wall, this.logical, this.node)
    try {
      localStorage.setItem(this.storageKey, ts)
    } catch {
      /* ignore */
    }
    return ts
  }
}

/** Wall-clock millis encoded in an HLC timestamp. */
export const hlcTime = (ts: string): number => Number(ts.split(':')[0]) || 0
