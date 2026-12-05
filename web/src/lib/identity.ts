// Who is this user, and which device is this? Two windows on one machine
// can act as two devices with ?device=laptop-a / ?device=tablet-b.

export interface Identity {
  userId: string
  deviceId: string
  label: string
  embedded: boolean
}

const safe = (s: string | null | undefined) => (s && /^[A-Za-z0-9_.:-]{1,64}$/.test(s) ? s : null)

function get(store: Storage, key: string): string | null {
  try {
    return store.getItem(key)
  } catch {
    return null
  }
}

function set(store: Storage, key: string, value: string) {
  try {
    store.setItem(key, value)
  } catch {
    /* ignore */
  }
}

function deviceKind(): string {
  const ua = navigator.userAgent
  if (/iPad|Tablet/i.test(ua) || (/Android/i.test(ua) && !/Mobile/i.test(ua))) return 'tablet'
  if (/Mobile|iPhone|Android/i.test(ua)) return 'phone'
  return 'laptop'
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

/**
 * @param signedInUser the verified account id when sign-in is on. It replaces
 *   the demo ?user= session, so a shared link can't open someone else's data.
 */
export function resolveIdentity(signedInUser?: string): Identity {
  const params = new URLSearchParams(location.search)
  // Split-screen frames carry their own ?device= and must not overwrite the
  // identity of the tab they are embedded in.
  const embedded = params.has('embed')
  let deviceId =
    safe(params.get('device')) ?? safe(get(sessionStorage, 'statesync.device')) ?? safe(get(localStorage, 'statesync.device'))
  if (!deviceId) {
    deviceId = `${deviceKind()}-${Math.random().toString(36).slice(2, 6)}`
    set(localStorage, 'statesync.device', deviceId)
  }
  if (!embedded) set(sessionStorage, 'statesync.device', deviceId)

  const labelParam = params.get('label')?.slice(0, 40)
  if (labelParam) set(localStorage, `statesync.label.${deviceId}`, labelParam)
  const label =
    get(localStorage, `statesync.label.${deviceId}`) ??
    deviceId.replace(/^(laptop|tablet|phone)-(.+)$/, (_, k: string, id: string) => `${cap(k)} ${id.toUpperCase()}`)

  if (signedInUser) return { userId: signedInUser, deviceId, label, embedded }

  const userParam = safe(params.get('user'))
  if (userParam) set(localStorage, 'statesync.user', userParam)
  // Each visitor gets a private demo session; a shared link (?user=) joins it.
  let userId = userParam ?? safe(get(localStorage, 'statesync.user'))
  if (!userId) {
    userId = `u_${Math.random().toString(36).slice(2, 8)}`
    set(localStorage, 'statesync.user', userId)
  }
  return { userId, deviceId, label, embedded }
}

export function newId(prefix: string): string {
  const t = Date.now().toString(36)
  const r = Array.from(crypto.getRandomValues(new Uint8Array(6)), (b) => (b % 36).toString(36)).join('')
  return `${prefix}_${t}${r}`
}
