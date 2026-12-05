// End-to-end run of the 2-minute demo script against a running server.
//
//   cd server && STATIC_DIR=../web/dist go run ./cmd/server   (or npm run dev in web/)
//   node e2e/demo.mjs [baseUrl] [screenshotDir]
//
// Two isolated browser contexts play Laptop A and Tablet B for a fresh user.

import { chromium } from 'playwright'
import { mkdirSync } from 'node:fs'

const BASE = process.argv[2] ?? 'http://localhost:8080'
const SHOTS = process.argv[3] ?? null
const user = `u_e2e_${Date.now().toString(36)}`
if (SHOTS) mkdirSync(SHOTS, { recursive: true })

const step = (msg) => console.log(`• ${msg}`)
const shot = async (page, name) => SHOTS && page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: true })

async function device(browser, id, label) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } })
  const page = await ctx.newPage()
  page.on('pageerror', (e) => console.error(`[${label}] page error:`, e.message))
  await page.goto(`${BASE}/?device=${id}&label=${encodeURIComponent(label)}&user=${user}`)
  await page.getByText('Online · synced').waitFor({ timeout: 15000 })
  return page
}

async function toggleNetwork(page) {
  await page.getByRole('button', { name: /Simulate problems/ }).click()
  await page.getByRole('switch').first().click()
  await page.getByRole('button', { name: /Simulate problems/ }).click()
}

const browser = await chromium.launch()
try {
  const laptop = await device(browser, 'laptop-a', 'Laptop A')

  step('Laptop: plan a trip up to step 3 (route)')
  await laptop.getByPlaceholder(/Sohar → Nizwa/).fill('Sohar → Nizwa diesel run')
  await laptop.getByRole('button', { name: 'Start planning' }).click()
  await laptop.getByText('Step 1 of 5').waitFor()
  const tripId = (await laptop.locator('h1 .font-mono').textContent()).trim()
  await laptop.getByRole('button', { name: /OM-4471/ }).click()
  await laptop.getByRole('button', { name: /Continue to assign driver/ }).click()
  await laptop.getByRole('button', { name: /R\. Al-Harthy/ }).click()
  await laptop.getByRole('button', { name: /Continue to set route/ }).click()
  for (const name of ['Nizwa', 'Bahla']) {
    await laptop.getByPlaceholder('Add a stop').fill(name)
    await laptop.getByRole('button', { name: 'Add', exact: true }).click()
  }
  await laptop.getByPlaceholder('Litres').fill('28500')
  await laptop.getByRole('button', { name: 'Save', exact: true }).click()
  await laptop.getByText('Online · synced').waitFor()

  step('Laptop: start typing a stop, then the Wi-Fi dies')
  await laptop.getByPlaceholder('Add a stop').fill('Ibri')
  await laptop.waitForTimeout(1200) // draft captured as ephemeral state and synced
  await toggleNetwork(laptop)
  await laptop.getByText(/^Offline · /).waitFor()
  await laptop.getByPlaceholder('Litres').fill('29000')
  await laptop.getByRole('button', { name: 'Save', exact: true }).click()
  await laptop.getByText('Offline · 1 change waiting').waitFor()
  await shot(laptop, '1-laptop-offline')

  step('Tablet: handoff card offers to continue')
  const tablet = await device(browser, 'tablet-b', 'Tablet B')
  await tablet.getByText('Continue from Laptop A').waitFor({ timeout: 10000 })
  const card = await tablet.getByText(/step 3\/5/).textContent()
  console.log(`  card: ${card.trim()}`)
  await tablet.getByText(/Was typing: stop “Ibri”/).waitFor()
  await shot(tablet, '2-tablet-handoff')
  await tablet.getByRole('button', { name: 'Resume here' }).click()
  await tablet.getByText('Step 3 of 5').waitFor()
  const draft = await tablet.getByPlaceholder('Add a stop').inputValue()
  if (draft !== 'Ibri') throw new Error(`draft not restored: ${draft}`)
  step('Tablet: same step, same unsaved stop ("Ibri") restored')

  step('Tablet: changes fuel quantity to 30,000 L')
  await tablet.getByPlaceholder('Litres').fill('30000')
  await tablet.getByRole('button', { name: 'Save', exact: true }).click()
  await tablet.getByText('Online · synced').waitFor()

  step('Laptop: reconnects → conflict card on a critical field')
  await toggleNetwork(laptop)
  await laptop.getByText('Fuel quantity was changed on two devices').waitFor({ timeout: 10000 })
  await tablet.getByText('Fuel quantity was changed on two devices').waitFor({ timeout: 10000 })
  await shot(laptop, '3-laptop-conflict')
  await laptop.getByRole('button', { name: /30,000 L/ }).click()
  await tablet.getByText('Fuel quantity was changed on two devices').waitFor({ state: 'detached', timeout: 10000 })
  step('Conflict resolved to 30,000 L on both devices')

  step('Tablet: add Ibri, move to dispatch')
  await tablet.getByRole('button', { name: 'Add', exact: true }).click()
  await tablet.getByRole('button', { name: /Continue to review/ }).click()
  await tablet.getByRole('button', { name: /Continue to dispatch/ }).click()
  await tablet.getByText('Step 5 of 5').waitFor()
  await laptop.getByText('Step 5 of 5').waitFor({ timeout: 10000 })
  step('Laptop followed the workflow to step 5 (synced XState machine)')

  step('Tablet: Dispatch, but the request is lost in transit')
  await tablet.getByRole('button', { name: /Simulate problems/ }).click()
  await tablet.getByRole('switch').nth(1).click()
  await tablet.getByRole('button', { name: /Simulate problems/ }).click()
  await tablet.getByRole('button', { name: `Dispatch ${tripId}` }).click()
  await laptop.getByText('Sent · no reply yet').first().waitFor({ timeout: 10000 })
  await shot(laptop, '4-laptop-sent-unconfirmed')

  step('Laptop: check status → server never got it → retry safely')
  await laptop.getByRole('button', { name: 'Check status' }).first().click()
  await laptop.getByText('The depot never received this request', { exact: false }).waitFor()
  await laptop.getByRole('button', { name: 'Retry', exact: true }).first().click()
  await laptop.getByText('Trip dispatched').waitFor({ timeout: 15000 })
  await tablet.getByText('Trip dispatched').waitFor({ timeout: 15000 })
  await shot(tablet, '5-tablet-dispatched')
  step('Dispatched exactly once; both devices agree')

  step('Timeline: rewind the session')
  await laptop.getByRole('button', { name: 'History' }).click()
  await laptop.getByText('State rebuilt at this point').waitFor()
  const slider = laptop.getByRole('slider', { name: 'Rewind position' })
  await slider.fill('3')
  await shot(laptop, '6-timeline')

  // Production build only: the service worker serves the app shell + WASM.
  const hasSW = await laptop.evaluate(async () => {
    if (!('serviceWorker' in navigator) || !(await navigator.serviceWorker.getRegistration())) return false
    await navigator.serviceWorker.ready
    return true
  })
  if (hasSW) {
    step('Laptop: cold reload with no network at all')
    await laptop.reload() // let the service worker take control of the page
    await laptop.getByText('Online · synced').waitFor()
    await laptop.context().setOffline(true)
    await laptop.goto(`${BASE}/?device=laptop-a&label=Laptop%20A&user=${user}&trip=${tripId}`)
    await laptop.getByText('Trip dispatched').waitFor({ timeout: 15000 })
    await laptop.getByText(/^Offline/).waitFor({ timeout: 15000 })
    await shot(laptop, '7-laptop-offline-reload')
    step('App opened from the service worker; trip restored from IndexedDB')
    await laptop.context().setOffline(false)
  }
  console.log('\nE2E demo passed ✔')
} finally {
  await browser.close()
}
