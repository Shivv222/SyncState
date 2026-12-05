import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { registerSW } from 'virtual:pwa-register'
import App from './App'
import { SignIn } from './components/SignIn'
import { SplitView } from './components/SplitView'
import { Auth, loadAuthConfig, setAuth } from './lib/auth'
import { resolveIdentity } from './lib/identity'
import { SyncClient } from './lib/sync'
import { SyncContext } from './lib/useSync'
import './index.css'

async function boot() {
  const root = createRoot(document.getElementById('root')!)
  const embedded = new URLSearchParams(location.search).has('embed')

  // Cache the app shell + WASM engine so the app opens with no network.
  if (import.meta.env.PROD && !embedded) registerSW({ immediate: true })

  // Does the server want a sign-in? (Remembered for offline starts.)
  const auth = new Auth(await loadAuthConfig())
  setAuth(auth)
  if (auth.enabled) {
    const error = await auth.handleRedirect()
    const user = auth.user
    if (!user) {
      root.render(<SignIn auth={auth} error={error} embedded={embedded} />)
      return
    }
  }

  const identity = resolveIdentity(auth.user?.sub)
  if (new URLSearchParams(location.search).get('view') === 'split') {
    // The split page is only a frame around two devices; it does not sync itself.
    root.render(<SplitView userId={identity.userId} />)
    return
  }
  const client = new SyncClient(identity)
  void client.start()
  root.render(
    <StrictMode>
      <SyncContext.Provider value={client}>
        <App />
      </SyncContext.Provider>
    </StrictMode>,
  )
}

void boot()
