// Sign-in. The server says which mode it runs in (GET /api/config):
//  - demo:    no sign-in; each browser gets a private random session (?user=).
//  - cognito: Amazon Cognito hosted sign-in page, authorization code + PKCE.
//             The ID token proves who you are; its `sub` is your user id.
//
// Offline-first: tokens live in localStorage, so the app opens and works
// with no network. A token only matters when talking to the server, and an
// expired one is refreshed on reconnect.

export type AuthConfig = { auth: 'demo' } | { auth: 'cognito'; region: string; clientId: string; domain: string }

interface Tokens {
  id: string
  refresh?: string
  exp: number // ms since epoch
}

const CFG_KEY = 'statesync.authConfig'
const TOK_KEY = 'statesync.tokens'
const PKCE_KEY = 'statesync.pkce'

function read<T>(key: string): T | null {
  try {
    const v = localStorage.getItem(key)
    return v ? (JSON.parse(v) as T) : null
  } catch {
    return null
  }
}

function write(key: string, v: unknown) {
  try {
    if (v == null) localStorage.removeItem(key)
    else localStorage.setItem(key, JSON.stringify(v))
  } catch {
    /* storage full or blocked */
  }
}

/** Ask the server how to sign in; fall back to the last answer when offline. */
export async function loadAuthConfig(): Promise<AuthConfig> {
  const ctl = new AbortController()
  const t = setTimeout(() => ctl.abort(), 4000)
  try {
    const res = await fetch('/api/config', { signal: ctl.signal, cache: 'no-store' })
    if (!res.ok) throw new Error(String(res.status))
    const cfg = (await res.json()) as AuthConfig
    write(CFG_KEY, cfg)
    return cfg
  } catch {
    return read<AuthConfig>(CFG_KEY) ?? { auth: 'demo' }
  } finally {
    clearTimeout(t)
  }
}

const b64url = (bytes: Uint8Array) =>
  btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '')

const randomString = (n: number) => b64url(crypto.getRandomValues(new Uint8Array(n)))

function decodeClaims(jwt: string): Record<string, unknown> | null {
  try {
    const part = jwt.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')
    const json = decodeURIComponent(
      Array.from(atob(part), (c) => '%' + c.charCodeAt(0).toString(16).padStart(2, '0')).join(''),
    )
    return JSON.parse(json) as Record<string, unknown>
  } catch {
    return null
  }
}

export class Auth {
  private refreshing: Promise<string | null> | null = null

  constructor(readonly config: AuthConfig) {}

  get enabled(): boolean {
    return this.config.auth === 'cognito'
  }

  private get cognito() {
    if (this.config.auth !== 'cognito') throw new Error('not in cognito mode')
    return this.config
  }

  private get redirectUri() {
    return `${location.origin}/`
  }

  get signedIn(): boolean {
    return Boolean(read<Tokens>(TOK_KEY)?.id)
  }

  /** Who is signed in, from the (locally stored) ID token. */
  get user(): { sub: string; email?: string } | null {
    const t = read<Tokens>(TOK_KEY)
    const c = t && decodeClaims(t.id)
    if (!c || typeof c.sub !== 'string') return null
    return { sub: c.sub, email: typeof c.email === 'string' ? c.email : undefined }
  }

  /** Send the browser to the Cognito sign-in page. */
  async signIn(): Promise<void> {
    const { domain, clientId } = this.cognito
    const verifier = randomString(48)
    const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier)))
    const state = randomString(16)
    // Keep the page's query (?device=, ?view=split…) to restore after sign-in.
    sessionStorage.setItem(PKCE_KEY, JSON.stringify({ verifier, state, back: location.search }))
    const q = new URLSearchParams({
      response_type: 'code',
      client_id: clientId,
      redirect_uri: this.redirectUri,
      scope: 'openid email profile',
      code_challenge_method: 'S256',
      code_challenge: b64url(digest),
      state,
    })
    location.assign(`https://${domain}/oauth2/authorize?${q}`)
  }

  signOut(): void {
    write(TOK_KEY, null)
    if (!this.enabled) return
    const { domain, clientId } = this.cognito
    const q = new URLSearchParams({ client_id: clientId, logout_uri: this.redirectUri })
    location.assign(`https://${domain}/logout?${q}`)
  }

  /**
   * Finish sign-in when Cognito sends the browser back with ?code=.
   * Returns an error message to show, or null.
   */
  async handleRedirect(): Promise<string | null> {
    const params = new URLSearchParams(location.search)
    const code = params.get('code')
    const err = params.get('error_description') ?? params.get('error')
    if (!code && !err) return null
    const saved = JSON.parse(sessionStorage.getItem(PKCE_KEY) ?? 'null') as { verifier: string; state: string; back: string } | null
    sessionStorage.removeItem(PKCE_KEY)
    history.replaceState(null, '', `${location.pathname}${saved?.back ?? ''}`)
    if (err) return err
    if (!saved || params.get('state') !== saved.state) return 'Sign-in could not be verified. Please try again.'
    const ok = await this.tokenRequest({
      grant_type: 'authorization_code',
      code: code!,
      redirect_uri: this.redirectUri,
      code_verifier: saved.verifier,
    })
    return ok === 'ok' ? null : 'Sign-in failed. Please try again.'
  }

  private async tokenRequest(body: Record<string, string>): Promise<'ok' | 'rejected' | 'unreachable'> {
    const { domain, clientId } = this.cognito
    let res: Response
    try {
      res = await fetch(`https://${domain}/oauth2/token`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams({ ...body, client_id: clientId }),
      })
    } catch {
      return 'unreachable'
    }
    if (!res.ok) return 'rejected'
    const t = (await res.json()) as { id_token: string; refresh_token?: string; expires_in: number }
    const prev = read<Tokens>(TOK_KEY)
    write(TOK_KEY, {
      id: t.id_token,
      // A refresh response carries no new refresh token: keep the old one.
      refresh: t.refresh_token ?? prev?.refresh,
      exp: Date.now() + t.expires_in * 1000,
    } satisfies Tokens)
    return 'ok'
  }

  /**
   * A current ID token for the server, refreshing it when it is about to
   * expire. Null in demo mode, or when the sign-in is gone for good.
   */
  async token(force = false): Promise<string | null> {
    if (!this.enabled) return null
    const t = read<Tokens>(TOK_KEY)
    if (!t) return null
    if (!force && t.exp - 60_000 > Date.now()) return t.id
    if (!t.refresh) return force ? null : t.id
    this.refreshing ??= this.tokenRequest({ grant_type: 'refresh_token', refresh_token: t.refresh })
      .then((r) => {
        if (r === 'rejected') {
          write(TOK_KEY, null) // refresh token revoked or expired: sign in again
          return null
        }
        return read<Tokens>(TOK_KEY)?.id ?? null
      })
      .finally(() => {
        this.refreshing = null
      })
    return this.refreshing
  }

  /** Headers for REST calls. */
  async headers(): Promise<Record<string, string>> {
    const tok = await this.token()
    return tok ? { Authorization: `Bearer ${tok}` } : {}
  }
}

let current = new Auth({ auth: 'demo' })

export function setAuth(a: Auth) {
  current = a
}

export function getAuth(): Auth {
  return current
}
